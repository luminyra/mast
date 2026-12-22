package memory

import (
	"context"
	"sync"

	appexp "github.com/luminyra/mast/internal/application/experiments"
	expdomain "github.com/luminyra/mast/internal/domain/experiments"
)

var _ appexp.Store = (*Experiments)(nil)

// Experiments is an appexp.Store in memory. Its Tx does not roll back.
type Experiments struct {
	mu      sync.Mutex
	exps    map[string]expdomain.Experiment
	results map[string]expdomain.Results
}

// NewExperiments returns an empty store.
func NewExperiments() *Experiments {
	return &Experiments{exps: map[string]expdomain.Experiment{}, results: map[string]expdomain.Results{}}
}

func (m *Experiments) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func (m *Experiments) CreateExperiment(_ context.Context, exp expdomain.Experiment) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.exps[exp.AppID+":"+exp.Env+":"+exp.ID] = exp
	return nil
}

func (m *Experiments) GetExperiment(_ context.Context, app, env, id string) (expdomain.Experiment, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.exps[app+":"+env+":"+id]
	return e, ok, nil
}

func (m *Experiments) LockExperiment(ctx context.Context, app, env, id string) (expdomain.Experiment, bool, error) {
	return m.GetExperiment(ctx, app, env, id)
}

func (m *Experiments) ListExperiments(_ context.Context, app, env string) ([]expdomain.Experiment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []expdomain.Experiment
	for _, e := range m.exps {
		if e.AppID == app && e.Env == env {
			out = append(out, e)
		}
	}
	return out, nil
}

func (m *Experiments) UpdateExperiment(_ context.Context, exp expdomain.Experiment) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.exps[exp.AppID+":"+exp.Env+":"+exp.ID] = exp
	return nil
}

func (m *Experiments) SaveResults(_ context.Context, app, env string, res expdomain.Results) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.results[app+":"+env+":"+res.ExperimentID] = res
	return nil
}

func (m *Experiments) GetResults(_ context.Context, app, env, id string) (expdomain.Results, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.results[app+":"+env+":"+id]
	return r, ok, nil
}
