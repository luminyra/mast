package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/luminyra/cask"
	appexp "github.com/luminyra/mast/internal/application/experiments"
	domain "github.com/luminyra/mast/internal/domain/experiments"
)

// ExperimentStore implements application/experiments.Store on PostgreSQL.
type ExperimentStore struct{ db *cask.DB }

var _ appexp.Store = (*ExperimentStore)(nil)

// NewExperimentStore returns an ExperimentStore backed by db.
func NewExperimentStore(db *cask.DB) *ExperimentStore { return &ExperimentStore{db: db} }

func (s *ExperimentStore) Tx(ctx context.Context, fn func(context.Context) error) error {
	return s.db.Tx(ctx, fn)
}

type experimentRow struct {
	ID             string    `db:"id"`
	AppID          string    `db:"app_id"`
	Env            string    `db:"env"`
	Name           string    `db:"name"`
	Hypothesis     string    `db:"hypothesis"`
	FlagKey        string    `db:"flag_key"`
	ControlVariant string    `db:"control_variant"`
	WeightsJSON    string    `db:"weights_json"`
	PrimaryJSON    string    `db:"primary_json"`
	GuardrailsJSON string    `db:"guardrails_json"`
	State          string    `db:"state"`
	WinningVariant string    `db:"winning_variant"`
	Conclusion     string    `db:"conclusion"`
	StartedAt      cask.Time `db:"started_at"`
	EndedAt        cask.Time `db:"ended_at"`
	CreatedAt      time.Time `db:"created_at"`
	UpdatedAt      time.Time `db:"updated_at"`
}

func (r experimentRow) toDomain() (domain.Experiment, error) {
	var weights []domain.VariantWeight
	if err := json.Unmarshal([]byte(r.WeightsJSON), &weights); err != nil {
		return domain.Experiment{}, err
	}
	var primary domain.MetricDefinition
	if err := json.Unmarshal([]byte(r.PrimaryJSON), &primary); err != nil {
		return domain.Experiment{}, err
	}
	var guardrails []domain.MetricDefinition
	if r.GuardrailsJSON != "" {
		if err := json.Unmarshal([]byte(r.GuardrailsJSON), &guardrails); err != nil {
			return domain.Experiment{}, err
		}
	}
	return domain.Experiment{
		ID:               r.ID,
		AppID:            r.AppID,
		Env:              r.Env,
		Name:             r.Name,
		Hypothesis:       r.Hypothesis,
		FlagKey:          r.FlagKey,
		ControlVariant:   r.ControlVariant,
		ExpectedWeights:  weights,
		PrimaryMetric:    primary,
		GuardrailMetrics: guardrails,
		State:            domain.State(r.State),
		WinningVariant:   r.WinningVariant,
		Conclusion:       r.Conclusion,
		StartedAt:        r.StartedAt.UTC(),
		EndedAt:          r.EndedAt.UTC(),
		CreatedAt:        r.CreatedAt.UTC(),
		UpdatedAt:        r.UpdatedAt.UTC(),
	}, nil
}

func (s *ExperimentStore) CreateExperiment(ctx context.Context, exp domain.Experiment) error {
	weights, err := json.Marshal(exp.ExpectedWeights)
	if err != nil {
		return err
	}
	primary, err := json.Marshal(exp.PrimaryMetric)
	if err != nil {
		return err
	}
	guardrails, err := json.Marshal(exp.GuardrailMetrics)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		INSERT INTO experiments (id, app_id, env, name, hypothesis, flag_key, control_variant, weights_json, primary_json, guardrails_json, state, winning_variant, conclusion, started_at, ended_at, created_at, updated_at)
		VALUES (@id, @app, @env, @name, @hyp, @flag, @ctrl, @weights::jsonb, @primary::jsonb, @guards::jsonb, @state, @win, @conc, @started, @ended, @created, @updated)`,
		cask.Args{
			"id": exp.ID, "app": exp.AppID, "env": exp.Env, "name": exp.Name, "hyp": exp.Hypothesis,
			"flag": exp.FlagKey, "ctrl": exp.ControlVariant, "weights": string(weights),
			"primary": string(primary), "guards": string(guardrails), "state": string(exp.State),
			"win": exp.WinningVariant, "conc": exp.Conclusion,
			"started": cask.Time{Time: exp.StartedAt},
			"ended":   cask.Time{Time: exp.EndedAt},
			"created": exp.CreatedAt, "updated": exp.UpdatedAt,
		})
	return err
}

func (s *ExperimentStore) GetExperiment(ctx context.Context, appID, env, id string) (domain.Experiment, bool, error) {
	return s.getExperiment(ctx, appID, env, id, "")
}

func (s *ExperimentStore) LockExperiment(ctx context.Context, appID, env, id string) (domain.Experiment, bool, error) {
	return s.getExperiment(ctx, appID, env, id, " FOR UPDATE")
}

func (s *ExperimentStore) getExperiment(ctx context.Context, appID, env, id, lock string) (domain.Experiment, bool, error) {
	row, err := s.db.Get[experimentRow](ctx, `
		SELECT id, app_id, env, name, hypothesis, flag_key, control_variant, weights_json::text, primary_json::text, guardrails_json::text, state, winning_variant, conclusion, started_at, ended_at, created_at, updated_at
		FROM experiments WHERE app_id = @app AND env = @env AND id = @id`+lock,
		cask.Args{"app": appID, "env": env, "id": id})
	if errors.Is(err, cask.ErrNotFound) {
		return domain.Experiment{}, false, nil
	}
	if err != nil {
		return domain.Experiment{}, false, err
	}
	exp, err := row.toDomain()
	return exp, err == nil, err
}

func (s *ExperimentStore) ListExperiments(ctx context.Context, appID, env string) ([]domain.Experiment, error) {
	rows, err := s.db.List[experimentRow](ctx, `
		SELECT id, app_id, env, name, hypothesis, flag_key, control_variant, weights_json::text, primary_json::text, guardrails_json::text, state, winning_variant, conclusion, started_at, ended_at, created_at, updated_at
		FROM experiments WHERE app_id = @app AND env = @env
		ORDER BY created_at DESC`,
		cask.Args{"app": appID, "env": env})
	if err != nil {
		return nil, err
	}
	out := make([]domain.Experiment, 0, len(rows))
	for _, r := range rows {
		exp, err := r.toDomain()
		if err != nil {
			return nil, err
		}
		out = append(out, exp)
	}
	return out, nil
}

func (s *ExperimentStore) UpdateExperiment(ctx context.Context, exp domain.Experiment) error {
	_, err := s.db.Exec(ctx, `
		UPDATE experiments SET
			state = @state,
			winning_variant = @win,
			conclusion = @conc,
			started_at = @started,
			ended_at = @ended,
			updated_at = @updated
		WHERE app_id = @app AND env = @env AND id = @id`,
		cask.Args{
			"app": exp.AppID, "env": exp.Env, "id": exp.ID,
			"state": string(exp.State), "win": exp.WinningVariant, "conc": exp.Conclusion,
			"started": cask.Time{Time: exp.StartedAt},
			"ended":   cask.Time{Time: exp.EndedAt},
			"updated": exp.UpdatedAt,
		})
	return err
}

func (s *ExperimentStore) SaveResults(ctx context.Context, appID, env string, res domain.Results) error {
	b, err := json.Marshal(res)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		INSERT INTO experiment_results (app_id, env, experiment_id, results_json, computed_at)
		VALUES (@app, @env, @id, @res::jsonb, @at)
		ON CONFLICT (app_id, env, experiment_id) DO UPDATE SET
			results_json = EXCLUDED.results_json,
			computed_at = EXCLUDED.computed_at`,
		cask.Args{"app": appID, "env": env, "id": res.ExperimentID, "res": string(b), "at": res.ComputedAt})
	return err
}

func (s *ExperimentStore) GetResults(ctx context.Context, appID, env, id string) (domain.Results, bool, error) {
	type resRow struct {
		ResultsJSON string `db:"results_json"`
	}
	r, err := s.db.Get[resRow](ctx, `
		SELECT results_json::text FROM experiment_results
		WHERE app_id = @app AND env = @env AND experiment_id = @id`,
		cask.Args{"app": appID, "env": env, "id": id})
	if errors.Is(err, cask.ErrNotFound) {
		return domain.Results{}, false, nil
	}
	if err != nil {
		return domain.Results{}, false, err
	}
	var res domain.Results
	if err := json.Unmarshal([]byte(r.ResultsJSON), &res); err != nil {
		return domain.Results{}, false, err
	}
	return res, true, nil
}
