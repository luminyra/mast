package flags

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	domain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/vane"
)

// EvalResult explains a flag evaluation for debugging and console Explain UI.
type EvalResult struct {
	Evaluation     vane.Evaluation
	ValueJSON      string
	ReleaseVersion int64
}

// SnapshotResult holds every client-visible flag evaluated for one caller.
type SnapshotResult struct {
	ReleaseVersion int64
	ETag           string
	Flags          map[string]vane.ClientFlag
}

// Evaluate runs vane.Evaluate for caller against the published release, the
// unpublished draft (when useDraft is true) or, when it is not empty, against
// documentJSON, which is of no release.
func (s *Service) Evaluate(ctx context.Context, appID, env, flagKey string, caller vane.Context, useDraft bool, documentJSON string) (EvalResult, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return EvalResult{}, err
	}
	var (
		engine  *vane.Flags
		version int64
	)
	switch {
	case documentJSON != "":
		doc, _, _, err := domain.ParseDocument(documentJSON)
		if err != nil {
			return EvalResult{}, err
		}
		if engine, err = vane.New(doc, vane.Options{}); err != nil {
			return EvalResult{}, err
		}
	case useDraft:
		d, err := s.GetDraft(ctx, appID, env)
		if err != nil {
			return EvalResult{}, err
		}
		if d.Unreadable {
			return EvalResult{}, draftError(domain.ErrUnreadable)
		}
		if engine, err = vane.New(d.Document, vane.Options{}); err != nil {
			return EvalResult{}, err
		}
		version = d.BaseVersion
	default:
		l, err := s.serving(ctx, appID, env)
		if err != nil {
			return EvalResult{}, err
		}
		engine, version = l.flags, l.release.Version
	}
	evalCtx := vane.NewContext(ctx, caller)
	ev := engine.Evaluate(evalCtx, flagKey)
	var valJSON string
	if ev.Value != nil {
		b, err := json.Marshal(ev.Value)
		if err != nil {
			return EvalResult{}, err
		}
		valJSON = string(b)
	}
	return EvalResult{Evaluation: ev, ValueJSON: valJSON, ReleaseVersion: version}, nil
}

// Snapshot evaluates every non-server-only, non-killed flag for caller and
// computes a stable ETag for conditional HTTP GET caching.
func (s *Service) Snapshot(ctx context.Context, appID, env string, caller vane.Context) (SnapshotResult, error) {
	l, err := s.serving(ctx, appID, env)
	if err != nil {
		return SnapshotResult{}, err
	}
	evalCtx := vane.NewContext(ctx, caller)
	snap := l.flags.Snapshot(evalCtx)
	payload, err := json.Marshal(snap)
	if err != nil {
		return SnapshotResult{}, err
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "v%d:%s", l.release.Version, payload))
	etag := `"` + hex.EncodeToString(sum[:12]) + `"`
	return SnapshotResult{
		ReleaseVersion: l.release.Version,
		ETag:           etag,
		Flags:          snap,
	}, nil
}
