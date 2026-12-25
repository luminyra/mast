package rpc

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/luminyra/conf/stored"
	adminv1 "github.com/luminyra/mast/api/gen/go/mast/admin/v1"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/application/settings"
	"github.com/luminyra/mast/internal/domain/fault"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Admin implements adminv1.AdminServiceServer. None of its answers has a
// secret, but for the one that was made by the call.
type Admin struct {
	adminv1.UnimplementedAdminServiceServer
	Service *settings.Service
	Auth    *Auth
	// Stale tells which environments of an app this replica does not serve the
	// latest release of. Nil tells of none.
	Stale func(app string) []appflags.Stale
}

// timestamp leaves out the zero time.
func timestamp(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

// problem says in words why stored settings cannot be used, without what the
// database has.
func problem(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, stored.ErrSealed):
		return "The stored secret cannot be opened: the key that sealed it is gone, or what is beside it was changed in the database."
	}
	return "The stored settings cannot be read."
}

func (s *Admin) app(a settings.App, all settings.Everything) *adminv1.App {
	out := &adminv1.App{
		AppId: a.ID, Enabled: a.Enabled, EventsOnly: a.EventsOnly, Console: a.ID == s.Auth.ConsoleApp, WardKeyHint: a.WardKeyHint, Revision: a.Revision,
		CreateTime: timestamp(a.CreateTime), UpdateTime: timestamp(a.UpdateTime),
	}
	if _, err := a.OpenWardKey(s.Service.Secrets); err != nil {
		out.WardKeyProblem = problem(err)
	}
	if s.Stale != nil {
		for _, x := range s.Stale(a.ID) {
			out.StaleFlags = append(out.StaleFlags, &adminv1.StaleFlags{Env: x.Env, Since: timestamp(x.Since), VersionInUse: x.InUse, UnreadableVersion: x.Unreadable})
		}
	}
	for _, k := range all.Keys {
		if k.App == a.ID {
			out.KeyCount++
		}
	}
	for _, w := range all.Webhooks {
		if w.App == a.ID {
			out.Webhook = s.webhook(w)
		}
	}
	return out
}

func (s *Admin) webhook(w settings.Webhook) *adminv1.Webhook {
	e := w.Shown()
	out := &adminv1.Webhook{Enabled: w.Enabled, UrlHint: w.Hints["url"], EventTypes: e.Events, SecretHint: w.Hints["secret"], Revision: w.Revision, UpdateTime: timestamp(w.UpdateTime)}
	if e.PreviousUntil.After(time.Now()) {
		out.PreviousSecretUntil = timestamp(e.PreviousUntil)
	}
	_, err := w.Open(s.Service.Secrets)
	out.Problem = problem(err)
	return out
}

func (s *Admin) ListApps(ctx context.Context, _ *adminv1.ListAppsRequest) (*adminv1.ListAppsResponse, error) {
	if _, err := s.Auth.Admit(ctx); err != nil {
		return nil, err
	}
	all, err := s.Service.Apps(ctx)
	if err != nil {
		return nil, err
	}
	out := &adminv1.ListAppsResponse{}
	for _, a := range all.Apps {
		out.Apps = append(out.Apps, s.app(a, all))
	}
	return out, nil
}

// get returns an app as it is now.
func (s *Admin) get(ctx context.Context, id string) (*adminv1.App, error) {
	all, err := s.Service.Apps(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(all.Apps, func(a settings.App) bool { return a.ID == id })
	if i < 0 {
		return nil, fault.NotFound("mast does not serve an app with this ID")
	}
	return s.app(all.Apps[i], all), nil
}

func (s *Admin) GetApp(ctx context.Context, r *adminv1.GetAppRequest) (*adminv1.App, error) {
	if _, err := s.Auth.Admit(ctx); err != nil {
		return nil, err
	}
	return s.get(ctx, r.GetAppId())
}

// change runs fn as who calls, and returns the app after it.
func (s *Admin) change(ctx context.Context, id string, fn func(by appflags.Actor) error) (*adminv1.App, error) {
	by, err := s.Auth.Admit(ctx)
	if err != nil {
		return nil, err
	}
	if err := fn(by); err != nil {
		return nil, err
	}
	return s.get(ctx, id)
}

func (s *Admin) CreateApp(ctx context.Context, r *adminv1.CreateAppRequest) (*adminv1.App, error) {
	return s.change(ctx, r.GetAppId(), func(by appflags.Actor) error { return s.Service.CreateApp(ctx, by, r.GetAppId(), r.GetEventsOnly()) })
}

func (s *Admin) EnableApp(ctx context.Context, r *adminv1.EnableAppRequest) (*adminv1.App, error) {
	return s.change(ctx, r.GetAppId(), func(by appflags.Actor) error { return s.Service.SwitchApp(ctx, by, r.GetAppId(), true) })
}

func (s *Admin) DisableApp(ctx context.Context, r *adminv1.DisableAppRequest) (*adminv1.App, error) {
	return s.change(ctx, r.GetAppId(), func(by appflags.Actor) error { return s.Service.SwitchApp(ctx, by, r.GetAppId(), false) })
}

func (s *Admin) SetEventsOnly(ctx context.Context, r *adminv1.SetEventsOnlyRequest) (*adminv1.App, error) {
	return s.change(ctx, r.GetAppId(), func(by appflags.Actor) error {
		return s.Service.SetEventsOnly(ctx, by, r.GetAppId(), r.GetEventsOnly())
	})
}

func (s *Admin) ListDeletedApps(ctx context.Context, _ *adminv1.ListDeletedAppsRequest) (*adminv1.ListDeletedAppsResponse, error) {
	if _, err := s.Auth.Admit(ctx); err != nil {
		return nil, err
	}
	list, err := s.Service.DeletedApps(ctx)
	if err != nil {
		return nil, err
	}
	out := &adminv1.ListDeletedAppsResponse{}
	for _, d := range list {
		out.Apps = append(out.Apps, &adminv1.DeletedApp{AppId: d.App, DeleteTime: timestamp(d.Time), DeletedBy: d.By})
	}
	return out, nil
}

func (s *Admin) DeleteApp(ctx context.Context, r *adminv1.DeleteAppRequest) (*adminv1.DeleteAppResponse, error) {
	by, err := s.Auth.Admit(ctx)
	if err != nil {
		return nil, err
	}
	return &adminv1.DeleteAppResponse{}, s.Service.DeleteApp(ctx, by, r.GetAppId())
}

func (s *Admin) SetWardKey(ctx context.Context, r *adminv1.SetWardKeyRequest) (*adminv1.App, error) {
	return s.change(ctx, r.GetAppId(), func(by appflags.Actor) error { return s.Service.SetWardKey(ctx, by, r.GetAppId(), r.GetKey()) })
}

var keyKinds = map[adminv1.AppKeyKind]settings.Kind{
	adminv1.AppKeyKind_APP_KEY_KIND_READ:    settings.Read,
	adminv1.AppKeyKind_APP_KEY_KIND_PUBLISH: settings.Publish,
}

func appKey(k settings.Key) *adminv1.AppKey {
	out := &adminv1.AppKey{KeyId: k.ID, Name: k.Name, Env: k.Env, Hint: k.Hint, CreateTime: timestamp(k.CreateTime), CreatedBy: k.CreatedBy}
	for kind, x := range keyKinds {
		if x == k.Kind {
			out.Kind = kind
		}
	}
	return out
}

func (s *Admin) ListAppKeys(ctx context.Context, r *adminv1.ListAppKeysRequest) (*adminv1.ListAppKeysResponse, error) {
	if _, err := s.Auth.Admit(ctx); err != nil {
		return nil, err
	}
	keys, err := s.Service.Keys(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	out := &adminv1.ListAppKeysResponse{}
	for _, k := range keys {
		out.Keys = append(out.Keys, appKey(k))
	}
	return out, nil
}

func (s *Admin) CreateAppKey(ctx context.Context, r *adminv1.CreateAppKeyRequest) (*adminv1.CreateAppKeyResponse, error) {
	by, err := s.Auth.Admit(ctx)
	if err != nil {
		return nil, err
	}
	k, secret, err := s.Service.CreateKey(ctx, by, r.GetAppId(), settings.NewKey{Name: r.GetName(), Kind: keyKinds[r.GetKind()], Env: r.GetEnv()})
	if err != nil {
		return nil, err
	}
	return &adminv1.CreateAppKeyResponse{Key: appKey(k), Secret: secret}, nil
}

func (s *Admin) RevokeAppKey(ctx context.Context, r *adminv1.RevokeAppKeyRequest) (*adminv1.RevokeAppKeyResponse, error) {
	by, err := s.Auth.Admit(ctx)
	if err != nil {
		return nil, err
	}
	return &adminv1.RevokeAppKeyResponse{}, s.Service.RevokeKey(ctx, by, r.GetAppId(), r.GetKeyId())
}

// saved returns the webhook of an app after a change that made a secret, or
// none.
func (s *Admin) saved(ctx context.Context, app, secret string, err error) (*adminv1.SaveWebhookResponse, error) {
	if err != nil {
		return nil, err
	}
	w, _, err := s.Service.Webhook(ctx, app)
	if err != nil {
		return nil, err
	}
	return &adminv1.SaveWebhookResponse{Webhook: s.webhook(w), Secret: secret}, nil
}

func (s *Admin) SaveWebhook(ctx context.Context, r *adminv1.SaveWebhookRequest) (*adminv1.SaveWebhookResponse, error) {
	by, err := s.Auth.Admit(ctx)
	if err != nil {
		return nil, err
	}
	secret, err := s.Service.SaveWebhook(ctx, by, r.GetAppId(), settings.NewWebhook{Enabled: r.GetEnabled(), URL: r.GetUrl(), Events: r.GetEventTypes(), Revision: r.GetRevision()})
	return s.saved(ctx, r.GetAppId(), secret, err)
}

func (s *Admin) RotateWebhookSecret(ctx context.Context, r *adminv1.RotateWebhookSecretRequest) (*adminv1.SaveWebhookResponse, error) {
	by, err := s.Auth.Admit(ctx)
	if err != nil {
		return nil, err
	}
	hours := min(max(r.GetOverlapHours(), -1), 1000) // RotateSecret refuses both.
	secret, err := s.Service.RotateSecret(ctx, by, r.GetAppId(), time.Duration(hours)*time.Hour)
	return s.saved(ctx, r.GetAppId(), secret, err)
}

func (s *Admin) DeleteWebhook(ctx context.Context, r *adminv1.DeleteWebhookRequest) (*adminv1.DeleteWebhookResponse, error) {
	by, err := s.Auth.Admit(ctx)
	if err != nil {
		return nil, err
	}
	return &adminv1.DeleteWebhookResponse{}, s.Service.DeleteWebhook(ctx, by, r.GetAppId())
}
