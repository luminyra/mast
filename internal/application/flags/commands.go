package flags

import (
	"context"
	"slices"

	domain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/writ"
)

// Every state-mutating use case of flags is a typed writ.Command built once
// on first use. Layers run outermost first:
//
//	Service.Layers  trace, metrics, and structured logging (otelwrit, writ.Log)
//	writ.Validate   input validation before opening any transaction
//	notifyHub       post-commit in-process long-poll notification (writ.After)
//	envTx           per-(appID, env) serialized store transaction
//
// Read operations (queries.go, evaluate.go, named.go, latest.go, PollRelease)
// are pure lightweight methods outside writ.
type commands struct {
	putDraft        writ.Command[PutDraft, domain.Draft]
	discardDraft    writ.Command[DiscardDraft, bool]
	publishRelease  writ.Command[PublishRelease, domain.Release]
	rollbackRelease writ.Command[RollbackRelease, domain.Release]
	killFlag        writ.Command[KillFlag, domain.Release]
	reportInstance  writ.Command[ReportInstance, domain.InstanceStatus]
	expireInstances writ.Command[ExpireInstances, struct{}]
}

func (s *Service) commands() *commands {
	s.cmdOnce.Do(func() {
		valid := writ.Validate()
		tx := envTx(s.store)
		notify := notifyHub(s.hub)
		chain := func(extra ...writ.Layer) []writ.Layer {
			return append(slices.Clone(s.Layers), extra...)
		}
		s.cmd = commands{
			putDraft:        writ.NewCommand("flags.PutDraft", putDraftHandler{s}, chain(valid, tx)...),
			discardDraft:    writ.NewCommand("flags.DiscardDraft", discardDraftHandler{s}, chain(valid, tx)...),
			publishRelease:  writ.NewCommand("flags.PublishRelease", publishReleaseHandler{s}, chain(valid, notify, tx)...),
			rollbackRelease: writ.NewCommand("flags.RollbackRelease", rollbackReleaseHandler{s}, chain(valid, notify, tx)...),
			killFlag:        writ.NewCommand("flags.KillFlag", killFlagHandler{s}, chain(valid, notify, tx)...),
			reportInstance:  writ.NewCommand("flags.ReportInstance", reportInstanceHandler{s}, chain(valid)...),
			expireInstances: writ.NewCommand("flags.ExpireInstances", expireInstancesHandler{s}, chain()...),
		}
	})
	return &s.cmd
}

type envScoped interface {
	envScope() (appID, env string)
}

// envTx runs a command in store.Tx serialized for its (appID, env) scope.
func envTx(store Store) writ.Middleware {
	return func(ctx context.Context, call writ.Call, next func(context.Context) error) error {
		scoped, ok := call.Input.(envScoped)
		if !ok {
			return next(ctx)
		}
		appID, env := scoped.envScope()
		return store.Tx(ctx, appID, env, next)
	}
}

// notifyHub wakes long-poll waiters once a release mutation commits.
func notifyHub(hub *Hub) writ.Middleware {
	return writ.After(func(_ context.Context, call writ.Call) {
		if hub == nil {
			return
		}
		if scoped, ok := call.Input.(envScoped); ok {
			appID, env := scoped.envScope()
			hub.Notify(appID, env)
		}
	})
}
