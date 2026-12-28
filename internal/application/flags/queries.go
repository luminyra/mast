package flags

import (
	"context"
	"errors"
	"maps"
	"math"
	"slices"
	"strconv"

	"github.com/luminyra/mast/internal/domain/fault"
	domain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/wake"
)

// GetDraft returns the current unpublished draft, Unreadable when it is, or
// synthesizes one from the latest release.
func (s *Service) GetDraft(ctx context.Context, appID, env string) (domain.Draft, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return domain.Draft{}, err
	}
	if d, ok, err := s.store.GetDraft(ctx, appID, env); err != nil && !errors.Is(err, domain.ErrUnreadable) {
		return domain.Draft{}, err
	} else if ok {
		return d, nil
	}
	rel, err := s.GetRelease(ctx, appID, env, 0)
	if err != nil {
		return domain.Draft{}, err
	}
	return domain.Draft{
		AppID:       appID,
		Env:         env,
		Document:    rel.Document,
		RawJSON:     rel.RawJSON,
		BaseVersion: rel.Version,
		UpdatedAt:   rel.PublishedAt,
	}, nil
}

// DiffDraft compares the current draft against the latest published release.
func (s *Service) DiffDraft(ctx context.Context, appID, env string) (int64, []domain.Change, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return 0, nil, err
	}
	rel, err := s.GetRelease(ctx, appID, env, 0)
	if err != nil {
		return 0, nil, err
	}
	draft, ok, err := s.store.GetDraft(ctx, appID, env)
	if err != nil {
		return 0, nil, draftError(err)
	}
	if !ok {
		return rel.Version, nil, nil
	}
	changes, err := domain.DiffDocuments(rel.Document, draft.Document)
	return rel.Version, changes, err
}

// GetRelease returns a version, Unreadable when it is, or the one in use when
// version == 0: the latest with the flags killed that were killed since, or while
// that cannot be read the last one that can. If no release has been published yet
// for (appID, env), version 0 with an empty document is returned.
func (s *Service) GetRelease(ctx context.Context, appID, env string, version int64) (domain.Release, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return domain.Release{}, err
	}
	if version == 0 {
		v, err := s.latest(ctx, appID, env, true)
		if err != nil {
			return domain.Release{}, err
		}
		if v.flags == nil {
			return domain.Release{}, v.errUnreadable("no flags are served")
		}
		rel := v.release
		rel.KilledBeside = v.noted
		return rel, nil
	}
	rel, ok, err := s.store.GetRelease(ctx, appID, env, version)
	if err != nil && !errors.Is(err, domain.ErrUnreadable) {
		return domain.Release{}, err
	}
	if err == nil && !ok {
		return domain.Release{}, fault.NotFound("release not found")
	}
	if rel.Unreadable {
		if rel.Flags, err = s.releasedFlags(ctx, appID, env, version); err != nil {
			return domain.Release{}, err
		}
	}
	return rel, nil
}

// releasedFlags returns the flags of a release that cannot be read, by key. For
// the latest it says which are killed now, for one before which were then.
func (s *Service) releasedFlags(ctx context.Context, appID, env string, version int64) ([]domain.ReleasedFlag, error) {
	in, err := s.store.ReleasedFlags(ctx, appID, env, version)
	if err != nil {
		return nil, err
	}
	v, err := s.latest(ctx, appID, env, false)
	if err != nil {
		return nil, err
	}
	out := make([]domain.ReleasedFlag, 0, len(in))
	for _, key := range slices.Sorted(maps.Keys(in)) {
		killed := in[key]
		if v.unreadable == version {
			killed = slices.Contains(v.killed, key)
		}
		out = append(out, domain.ReleasedFlag{Key: key, Killed: killed})
	}
	return out, nil
}

// ListReleases returns a page of releases, the newest first, and the token
// of the next page, empty on the last.
func (s *Service) ListReleases(ctx context.Context, appID, env, pageToken string, limit int) ([]domain.Release, string, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return nil, "", err
	}
	before := int64(math.MaxInt64)
	if pageToken != "" {
		var err error
		if before, err = strconv.ParseInt(pageToken, 10, 64); err != nil {
			return nil, "", fault.Invalid("invalid page_token", nil)
		}
	}
	if limit <= 0 {
		limit = 20
	}
	limit = min(limit, 100)
	// One more tells whether there is another page.
	list, err := s.store.ListReleases(ctx, appID, env, before, limit+1)
	if err != nil || len(list) <= limit {
		return list, "", err
	}
	list = list[:limit]
	return list, strconv.FormatInt(list[limit-1].Version, 10), nil
}

// ListAudit queries the app's wake audit trail.
func (s *Service) ListAudit(ctx context.Context, appID string, q wake.Query) (wake.Page, error) {
	if s.audit == nil {
		return wake.Page{}, nil
	}
	return s.audit.Query(ctx, appID, q)
}

// ListInstances returns the backend replicas of (appID, env) that still
// report.
func (s *Service) ListInstances(ctx context.Context, appID, env string) ([]domain.InstanceStatus, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return nil, err
	}
	return s.store.ListInstances(ctx, appID, env, s.now().Add(-s.InstanceTTL))
}
