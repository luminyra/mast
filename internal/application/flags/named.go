package flags

import (
	"context"
	"errors"
	"maps"
	"slices"

	domain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/vane"
)

// NamedSubject is a rule that lists a subject by its ID, in what an
// environment serves or in its draft.
type NamedSubject struct {
	Env string
	// Version is of the latest release, or 0 for the draft.
	Version int64
	Flag    string
	Rule    string
	Subject string
}

// NamedSubjects returns the rules of an app that name one of the subjects that
// among picks, in the latest release and the draft of each environment. It
// asks among about every subject that a rule names, and every value of an
// attribute, since a subject can be matched by one too.
func (s *Service) NamedSubjects(ctx context.Context, appID string, among func(ctx context.Context, subjects []string) (map[string]bool, error)) ([]NamedSubject, error) {
	envs, err := s.store.ListEnvs(ctx, appID)
	if err != nil {
		return nil, err
	}
	var named []NamedSubject
	for _, env := range envs {
		if domain.ValidateEnv(env) != nil {
			continue
		}
		v, err := s.read(ctx, appID, env)
		if err != nil {
			return nil, err
		}
		if v.release.Version > 0 {
			named = append(named, namedIn(v.release.Document, env, v.release.Version)...)
		}
		draft, ok, err := s.store.GetDraft(ctx, appID, env)
		if err != nil && !errors.Is(err, domain.ErrUnreadable) {
			return nil, err
		}
		if ok {
			named = append(named, namedIn(draft.Document, env, 0)...)
		}
	}
	if len(named) == 0 {
		return nil, nil
	}
	subjects := make([]string, len(named))
	for i, n := range named {
		subjects[i] = n.Subject
	}
	slices.Sort(subjects)
	picked, err := among(ctx, slices.Compact(subjects))
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(named, func(n NamedSubject) bool { return !picked[n.Subject] }), nil
}

func namedIn(doc vane.Document, env string, version int64) []NamedSubject {
	var out []NamedSubject
	for _, key := range slices.Sorted(maps.Keys(doc.Flags)) {
		for _, rule := range doc.Flags[key].Rules {
			subjects := slices.Clone(rule.Subjects)
			for _, values := range rule.Attributes {
				subjects = append(subjects, values...)
			}
			slices.Sort(subjects)
			for _, id := range slices.Compact(subjects) {
				out = append(out, NamedSubject{Env: env, Version: version, Flag: key, Rule: rule.ID, Subject: id})
			}
		}
	}
	return out
}
