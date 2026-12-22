package ids

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync/atomic"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/resil"
)

// Node is a replica's hold on its node ID, a row of the nodes table that it
// renews every third of TTL. It works in this order: Claim, Run until the
// replica stops, Release.
type Node struct {
	DB     *cask.DB
	ID     int64
	Logger *slog.Logger
	// TTL is how long the ID stays with a replica that crashed. Zero means
	// 30 seconds.
	TTL time.Duration

	owner string
	until atomic.Pointer[time.Time]
}

func (n *Node) ttl() time.Duration { return cmp.Or(n.TTL, 30*time.Second) }

// held reports whether no other replica can have taken the ID.
func (n *Node) held() bool {
	until := n.until.Load()
	return until != nil && time.Now().Before(*until)
}

// hold notes that the database confirmed the ID in a query begun at started.
// It ends a little before the row does.
func (n *Node) hold(started time.Time) {
	until := started.Add(n.ttl() - n.ttl()/10)
	n.until.Store(&until)
}

// Claim takes the ID. When another replica holds it, Claim waits until
// either the hold runs out, since that replica crashed, or is renewed, since
// it runs, which is an error.
func (n *Node) Claim(ctx context.Context) error {
	n.owner = rand.Text()
	host, _ := os.Hostname()
	var first time.Time
	for {
		started := time.Now()
		_, err := n.DB.Get[string](ctx, `
			INSERT INTO nodes (id, owner, host, expires_at)
			VALUES (@id, @owner, @host, now() + @ttl * interval '1 microsecond')
			ON CONFLICT (id) DO UPDATE SET owner = excluded.owner, host = excluded.host, expires_at = excluded.expires_at
			WHERE nodes.expires_at <= now()
			RETURNING owner`, cask.Args{"id": n.ID, "owner": n.owner, "host": host, "ttl": n.ttl().Microseconds()})
		if err == nil {
			n.hold(started)
			return nil
		}
		if !errors.Is(err, cask.ErrNotFound) {
			return fmt.Errorf("node_id %d: %w", n.ID, err)
		}
		holder, err := n.DB.Get[struct {
			Host      string    `db:"host"`
			ExpiresAt time.Time `db:"expires_at"`
		}](ctx, `SELECT host, expires_at FROM nodes WHERE id = @id`, cask.Args{"id": n.ID})
		switch {
		case errors.Is(err, cask.ErrNotFound):
			continue // given back just now
		case err != nil:
			return fmt.Errorf("node_id %d: %w", n.ID, err)
		case first.IsZero():
			first = holder.ExpiresAt
			n.Logger.WarnContext(ctx, "node_id is held by another replica; waiting to see whether it still runs",
				slog.Int64("node_id", n.ID), slog.String("host", holder.Host), slog.Time("expires", first))
		case !holder.ExpiresAt.Equal(first):
			return fmt.Errorf("node_id %d is in use by the replica on host %q: give each replica a node_id of its own", n.ID, holder.Host)
		}
		if !resil.Sleep(ctx, min(n.ttl()/30, time.Second)) {
			return fmt.Errorf("node_id %d is held by the replica on host %q: %w", n.ID, holder.Host, context.Cause(ctx))
		}
	}
}

// Run renews the hold until ctx ends. While the database cannot be reached
// it goes on trying, and no IDs are made once the hold ran out. It fails
// when another replica took the ID meanwhile.
func (n *Node) Run(ctx context.Context) error {
	every := n.ttl() / 3
	for resil.Sleep(ctx, every) {
		started := time.Now()
		renew, cancel := context.WithTimeout(ctx, every)
		res, err := n.DB.Exec(renew, `
			UPDATE nodes SET expires_at = now() + @ttl * interval '1 microsecond'
			WHERE id = @id AND owner = @owner`, cask.Args{"id": n.ID, "owner": n.owner, "ttl": n.ttl().Microseconds()})
		cancel()
		var rows int64
		if err == nil {
			rows, err = res.RowsAffected()
		}
		switch {
		case err != nil && ctx.Err() != nil: // stopping
		case err != nil:
			n.Logger.WarnContext(ctx, "node_id not renewed", slog.Int64("node_id", n.ID), slog.Any("error", err))
		case rows == 0:
			n.until.Store(nil)
			return fmt.Errorf("node_id %d was taken by another replica while this one could not renew it", n.ID)
		default:
			n.hold(started)
		}
	}
	return nil
}

// Release gives the ID back, for the next replica to take at once.
func (n *Node) Release(ctx context.Context) error {
	n.until.Store(nil)
	_, err := n.DB.Exec(ctx, `DELETE FROM nodes WHERE id = @id AND owner = @owner`, cask.Args{"id": n.ID, "owner": n.owner})
	return err
}
