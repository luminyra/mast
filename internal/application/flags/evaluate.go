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

// Evaluate runs vane.Evaluate for caller against either the published release
// or the unpublished draft (when useDraft is true).
func (s *Service) Evaluate(ctx context.Context, appID, env, flagKey string, caller vane.Context, useDraft bool) (EvalResult, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return EvalResult{}, err
	}
	var (
		doc     vane.Document
		version int64
	)
	if useDraft {
		d, err := s.GetDraft(ctx, appID, env)
		if err != nil {
			return EvalResult{}, err
		}
		doc, version = d.Document, d.BaseVersion
	} else {
		rel, err := s.GetRelease(ctx, appID, env, 0)
		if err != nil {
			return EvalResult{}, err
		}
		doc, version = rel.Document, rel.Version
	}
	engine, err := vane.New(doc, vane.Options{})
	if err != nil {
		return EvalResult{}, err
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
	if err := domain.ValidateEnv(env); err != nil {
		return SnapshotResult{}, err
	}
	rel, err := s.GetRelease(ctx, appID, env, 0)
	if err != nil {
		return SnapshotResult{}, err
	}
	engine, err := vane.New(rel.Document, vane.Options{})
	if err != nil {
		return SnapshotResult{}, err
	}
	evalCtx := vane.NewContext(ctx, caller)
	snap := engine.Snapshot(evalCtx)
	payload, err := json.Marshal(snap)
	if err != nil {
		return SnapshotResult{}, err
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "v%d:%s", rel.Version, payload))
	etag := `"` + hex.EncodeToString(sum[:12]) + `"`
	return SnapshotResult{
		ReleaseVersion: rel.Version,
		ETag:           etag,
		Flags:          snap,
	}, nil
}
