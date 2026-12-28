package settings

import (
	"context"
	"slices"

	"github.com/luminyra/writ"
)

// Every state-mutating use case of settings is a typed writ.Command built once
// on first use. Layers run outermost first:
//
//	Service.Layers  trace, metrics, and structured logging (otelwrit, writ.Log)
//	writ.Validate   input validation before any network or database I/O
//	before          pre-transaction checks/normalization (e.g., Ward HTTP calls, URL check)
//	notifyChanged   post-commit live settings reload notification (writ.After)
//	Service.Commit  store transaction (defaults to writ.Transaction(s.Store))
//
// AppGone checks whether the app exists before opening a Touch transaction so
// unknown apps never bump settings_revision.
//
// Read operations (queries.go: Apps, DeletedApps, Keys, Webhook) are pure
// lightweight methods outside writ.
type commands struct {
	createApp     writ.Command[CreateApp, struct{}]
	switchApp     writ.Command[SwitchApp, struct{}]
	setEventsOnly writ.Command[SetEventsOnly, struct{}]
	deleteApp     writ.Command[DeleteApp, struct{}]
	appGone       writ.Command[AppGone, struct{}]
	setWardKey    writ.Command[SetWardKey, struct{}]
	createKey     writ.Command[CreateKey, CreatedKey]
	revokeKey     writ.Command[RevokeKey, struct{}]
	saveWebhook   writ.Command[SaveWebhook, string]
	rotateSecret  writ.Command[RotateSecret, string]
	deleteWebhook writ.Command[DeleteWebhook, struct{}]
}

func (s *Service) commands() *commands {
	s.cmdOnce.Do(func() {
		commit := s.Commit
		if commit == nil {
			commit = writ.Transaction(s.Store)
		}
		valid := writ.Validate()
		changed := notifyChanged(s)
		chain := func(extra ...writ.Layer) []writ.Layer {
			return append(slices.Clone(s.Layers), extra...)
		}

		ca, swk, swh := createAppHandler{s}, setWardKeyHandler{s}, saveWebhookHandler{s}
		s.cmd = commands{
			createApp:     writ.NewCommand("settings.CreateApp", ca, chain(valid, before[CreateApp, struct{}](ca.prepare), changed, commit)...),
			switchApp:     writ.NewCommand("settings.SwitchApp", switchAppHandler{s}, chain(changed, commit)...),
			setEventsOnly: writ.NewCommand("settings.SetEventsOnly", setEventsOnlyHandler{s}, chain(changed, commit)...),
			deleteApp:     writ.NewCommand("settings.DeleteApp", deleteAppHandler{s}, chain(changed, commit)...),
			appGone:       writ.NewCommand("settings.AppGone", appGoneHandler{s}, chain()...),
			setWardKey:    writ.NewCommand("settings.SetWardKey", swk, chain(valid, before[SetWardKey, struct{}](swk.prepare), changed, commit)...),
			createKey:     writ.NewCommand("settings.CreateKey", createKeyHandler{s}, chain(valid, changed, commit)...),
			revokeKey:     writ.NewCommand("settings.RevokeKey", revokeKeyHandler{s}, chain(changed, commit)...),
			saveWebhook:   writ.NewCommand("settings.SaveWebhook", swh, chain(before[SaveWebhook, string](swh.prepare), changed, commit)...),
			rotateSecret:  writ.NewCommand("settings.RotateSecret", rotateSecretHandler{s}, chain(valid, changed, commit)...),
			deleteWebhook: writ.NewCommand("settings.DeleteWebhook", deleteWebhookHandler{s}, chain(changed, commit)...),
		}
	})
	return &s.cmd
}

// notifyChanged calls s.Changed once a command commits.
func notifyChanged(s *Service) writ.Middleware {
	return writ.After(func(ctx context.Context, _ writ.Call) {
		if s.Changed != nil {
			s.Changed(ctx)
		}
	})
}

// before runs prepare on each input before the rest of the chain, outside any
// database transaction (for external calls such as Ward checks and URL checks).
func before[In, Out any](prepare func(context.Context, In) (In, error)) writ.Decorator[In, Out] {
	return func(_ writ.Info, next writ.Handler[In, Out]) writ.Handler[In, Out] {
		return writ.Func[In, Out](func(ctx context.Context, in In) (Out, error) {
			in, err := prepare(ctx, in)
			if err != nil {
				var zero Out
				return zero, err
			}
			return next.Handle(ctx, in)
		})
	}
}
