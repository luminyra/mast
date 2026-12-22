// Package ids generates time-ordered unique string IDs using ordo, under a
// node ID that one replica alone holds.
package ids

import (
	"context"
	"errors"
	"strconv"

	"github.com/luminyra/ordo"
)

// ErrNotHeld reports that this replica does not hold its node ID for sure,
// so another may make the same IDs.
var ErrNotHeld = errors.New("ids: node_id not held; the database has not confirmed it in time")

// Generator wraps an ordo Snowflake generator and formats prefixed string IDs.
type Generator struct {
	node   *Node
	prefix string
	gen    *ordo.Generator
}

// New creates a Generator with prefix (e.g. "ev_" or "exp_") that makes IDs
// while node is held.
func New(ctx context.Context, node *Node, prefix string) (*Generator, error) {
	g, err := ordo.NewGenerator(ctx, ordo.StaticNode(node.ID), ordo.GeneratorConfig{})
	if err != nil {
		return nil, err
	}
	return &Generator{node: node, prefix: prefix, gen: g}, nil
}

// Next returns the next unique time-ordered string ID.
func (g *Generator) Next() (string, error) {
	if !g.node.held() {
		return "", ErrNotHeld
	}
	id, err := g.gen.Next()
	if err != nil {
		return "", err
	}
	return g.prefix + strconv.FormatInt(id, 36), nil
}

// Close releases the underlying ordo generator.
func (g *Generator) Close(ctx context.Context) error { return g.gen.Close(ctx) }
