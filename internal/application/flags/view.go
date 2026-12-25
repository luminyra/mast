package flags

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/luminyra/mast/internal/domain/fault"
	domain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/vane"
)

// view is what an environment serves: the latest release or, while that cannot
// be read, the last one that can, with every flag killed that is killed.
type view struct {
	Latest
	// release is what is served, of Version 0 before the first and when none can
	// be read. flags is it compiled, nil in the latter case.
	release domain.Release
	flags   *vane.Flags
	// unreadable is the latest version when it cannot be read, 0 when it can.
	unreadable int64
	why        error // of unreadable
	// killed are all flags that are killed, sorted: those of release and others
	// that it does not have.
	killed []string
	// noted are the flags of release that are killed, though not in it as it was
	// published.
	noted []string
}

// beside returns what a backend that has the release in use, or one that cannot
// be read, does not know to be killed: all that is, when a kill is in no release
// that it could have. After a release that has a flag no more, a kill of it is
// nobody's concern until the flag comes back.
func (v view) beside() []string {
	if v.unreadable > 0 {
		return v.killed
	}
	for _, key := range v.Kills {
		if _, ok := v.release.Document.Flags[key]; ok {
			return domain.KilledFlags(v.release.Document)
		}
	}
	return nil
}

// read returns the view of an environment as the database has it.
func (s *Service) read(ctx context.Context, appID, env string) (view, error) {
	at, err := s.store.Latest(ctx, appID, env)
	if err != nil {
		return view{}, err
	}
	return s.readAt(ctx, appID, env, at)
}

func (s *Service) readAt(ctx context.Context, appID, env string, at Latest) (view, error) {
	v := view{Latest: at}
	v.release.AppID, v.release.Env = appID, env
	extra := slices.Clone(at.Kills)
	if at.Version == 0 {
		v.release.Document, v.release.RawJSON, v.release.SHA256 = domain.EmptyDocument()
	} else {
		rel, _, err := s.store.GetRelease(ctx, appID, env, at.Version)
		if err != nil && !errors.Is(err, domain.ErrUnreadable) {
			return view{}, err
		}
		if err == nil {
			v.release = rel
			v.flags, err = vane.New(rel.Document, vane.Options{})
		}
		if err != nil {
			v.unreadable, v.why = at.Version, err
			killed, err := s.readBefore(ctx, &v)
			if err != nil {
				return view{}, err
			}
			extra = append(extra, killed...)
		}
	}
	for _, key := range extra {
		if f, ok := v.release.Document.Flags[key]; ok && !f.Killed {
			v.noted = append(v.noted, key)
		}
	}
	slices.Sort(v.noted)
	v.noted = slices.Compact(v.noted)
	if len(v.noted) > 0 {
		var err error
		if v.release.Document, v.release.RawJSON, v.release.SHA256, err = domain.SetKilled(v.release.Document, true, v.noted...); err != nil {
			return view{}, err
		}
	}
	if len(v.noted) > 0 || at.Version == 0 {
		var err error
		if v.flags, err = vane.New(v.release.Document, vane.Options{}); err != nil {
			return view{}, err
		}
	}
	v.killed = append(domain.KilledFlags(v.release.Document), extra...)
	slices.Sort(v.killed)
	v.killed = slices.Compact(v.killed)
	return v, nil
}

// readBefore has v serve the last release that can be read, if any. It returns
// the flags that the ones after it have as killed: a mast that can read them may
// have killed those, and this one must not serve them.
func (s *Service) readBefore(ctx context.Context, v *view) ([]string, error) {
	appID, env := v.release.AppID, v.release.Env
	v.release, v.flags = domain.Release{AppID: appID, Env: env}, nil
	killed := map[string]bool{} // by flag, as the newest of them says
	for before := int64(math.MaxInt64); ; {
		list, err := s.store.ListReleases(ctx, appID, env, before, 20)
		if err != nil {
			return nil, err
		}
		for _, r := range list {
			before = r.Version
			if !r.Unreadable {
				if flags, err := vane.New(r.Document, vane.Options{}); err == nil {
					v.release, v.flags = r, flags
					list = nil
					break
				}
			}
			in, err := s.store.ReleasedFlags(ctx, appID, env, r.Version)
			if err != nil {
				return nil, err
			}
			for key, is := range in {
				if _, newer := killed[key]; !newer {
					killed[key] = is
				}
			}
		}
		if len(list) == 0 {
			maps.DeleteFunc(killed, func(_ string, is bool) bool { return !is })
			return slices.Collect(maps.Keys(killed)), nil
		}
	}
}

// errUnreadable says that what cannot be done while the latest release cannot be
// read, and how to go on.
func (v view) errUnreadable(what string) error {
	how := fmt.Sprintf("roll back to v%d, with over_unreadable_version %d, or run a mast that can read v%d", v.release.Version, v.unreadable, v.unreadable)
	if v.release.Version == 0 {
		how = fmt.Sprintf("no release before it can be read either, so run a mast that can read v%d", v.unreadable)
	}
	return fault.Precondition(fmt.Sprintf("release v%d cannot be read by this mast, so %s: %s", v.unreadable, what, how))
}
