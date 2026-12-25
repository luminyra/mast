package flags

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/luminyra/mast/event"
	domain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/vane"
)

// compose fills in the document and the comment of a release that is to follow
// v, and returns the action to audit.
type compose func(ctx context.Context, v view, rel *domain.Release) (AuditEvent, error)

// release makes the next release of an environment, audits it and tells of it.
// It does not while the latest cannot be read, unless that is version over.
func (s *Service) release(ctx context.Context, appID, env string, over int64, actor Actor, fill compose) (domain.Release, error) {
	var rel domain.Release
	err := s.change(ctx, appID, env, func(ctx context.Context, v view) (err error) {
		switch {
		case v.unreadable > 0 && over == 0:
			return v.errUnreadable("nothing can be published after it")
		case v.unreadable != over:
			return errReleased(v.Version)
		}
		rel, err = s.releaseAfter(ctx, v, actor, fill)
		return err
	})
	return rel, err
}

// change runs fn in a transaction, while nobody else changes the environment,
// and tells backends of it.
func (s *Service) change(ctx context.Context, appID, env string, fn func(ctx context.Context, v view) error) error {
	if err := domain.ValidateEnv(env); err != nil {
		return err
	}
	if err := s.store.Tx(ctx, appID, env, func(ctx context.Context) error {
		v, err := s.read(ctx, appID, env)
		if err != nil {
			return err
		}
		return fn(ctx, v)
	}); err != nil {
		return err
	}
	s.hub.Notify(appID, env)
	return nil
}

func (s *Service) releaseAfter(ctx context.Context, v view, actor Actor, fill compose) (domain.Release, error) {
	appID, env := v.release.AppID, v.release.Env
	rel := domain.Release{AppID: appID, Env: env, Version: v.Version + 1, PublishedBy: actor.ID, PublishedAt: s.now()}
	audited, err := fill(ctx, v, &rel)
	if err != nil {
		return domain.Release{}, err
	}
	if err := s.store.CreateRelease(ctx, rel); err != nil {
		return domain.Release{}, err
	}
	// From here on the release says of its flags whether they are killed. A kill
	// of one that it does not have stays noted, for when the flag comes back.
	if len(v.Kills) > 0 {
		if err := s.store.DeleteKills(ctx, appID, env, slices.Collect(maps.Keys(rel.Document.Flags))); err != nil {
			return domain.Release{}, err
		}
	}
	killed := domain.KilledFlags(rel.Document)
	if len(killed) > 0 {
		audited.Attrs["killed_flags"] = killed
	}
	audited.App, audited.ActorKind, audited.ActorID = appID, actor.Kind, actor.ID
	audited.Outcome, audited.Reason = "success", rel.Comment
	if err := s.recordAudit(ctx, audited); err != nil {
		return domain.Release{}, err
	}
	if s.publisher == nil {
		return rel, nil
	}
	return rel, s.publisher.PublishRelease(ctx, event.ReleasePublishedData{
		AppID:       appID,
		Env:         env,
		Version:     rel.Version,
		SHA256:      rel.SHA256,
		Comment:     rel.Comment,
		PublishedBy: actor.ID,
		KilledFlags: killed,
	})
}

// keepKilled returns doc, which is to follow v, with every flag killed that is
// killed there or was when last released, and its canonical JSON and hash.
// KillFlag alone takes a kill switch back.
func (s *Service) keepKilled(ctx context.Context, v view, doc vane.Document) (vane.Document, string, string, error) {
	var keep, ask []string
	for key, f := range doc.Flags {
		if f.Killed {
			continue
		}
		_, known := v.release.Document.Flags[key]
		switch {
		case slices.Contains(v.killed, key):
			keep = append(keep, key)
		case !known || v.unreadable > 0:
			// It may have been removed while it was killed.
			ask = append(ask, key)
		}
	}
	if v.Version > 0 && len(ask) > 0 {
		killed, err := s.store.KilledWhenLastReleased(ctx, v.release.AppID, v.release.Env, ask)
		if err != nil {
			return vane.Document{}, "", "", err
		}
		keep = append(keep, killed...)
	}
	return domain.SetKilled(doc, true, keep...)
}

func releaseID(rel *domain.Release) string { return fmt.Sprintf("%s@v%d", rel.Env, rel.Version) }
