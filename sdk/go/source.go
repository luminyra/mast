package mast

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	mastv1 "github.com/luminyra/mast/api/gen/go/mast/v1"
	"github.com/luminyra/resil"
	"github.com/luminyra/vane"
)

// SyncConfig configures how Syncer keeps a local *vane.Flags synchronized with mast.
type SyncConfig struct {
	AppID       string
	Env         string
	Service     string
	InstanceID  string
	SDKVersion  string
	CachePath   string
	PollSeconds int32
	RetryDelay  time.Duration
	Logger      *slog.Logger
}

type cachedRelease struct {
	Version      int64  `json:"version"`
	DocumentJSON string `json:"document_json"`
}

// Syncer long-polls mast for flag releases, updates a local *vane.Flags
// atomically, persists a disk cache for offline startup, and reports applied
// or rejected versions back to mast, also with each poll that brings nothing
// new, for mast to know that the instance is there.
//
// While the app is turned off at mast, the flags stay as they are, but for those
// that are killed there: these are killed here too, and in the cache. So are
// flags that are killed while mast cannot read its latest release.
type Syncer struct {
	client  *Client
	flags   *vane.Flags
	cfg     SyncConfig
	version atomic.Int64

	// mast may tell that flags are killed without a release: while the app is
	// turned off, which off says, and while mast cannot read its latest release.
	// told is what it told last.
	off  bool
	told []string
}

// NewSyncer constructs a Syncer bound to client and flags.
func NewSyncer(client *Client, flags *vane.Flags, cfg SyncConfig) *Syncer {
	if cfg.Env == "" {
		cfg.Env = "prod"
	}
	if cfg.PollSeconds <= 0 {
		cfg.PollSeconds = 25
	}
	if cfg.RetryDelay <= 0 {
		cfg.RetryDelay = 2 * time.Second
	}
	if cfg.InstanceID == "" {
		host, _ := os.Hostname()
		cfg.InstanceID = fmt.Sprintf("%s-%d", host, os.Getpid())
	}
	if cfg.SDKVersion == "" {
		cfg.SDKVersion = "mast-go/0.1.0"
	}
	return &Syncer{client: client, flags: flags, cfg: cfg}
}

// Version returns the latest applied release version.
func (s *Syncer) Version() int64 { return s.version.Load() }

// LoadCache loads the last saved release from CachePath (if present) so the
// service can start even while mast is unreachable.
func (s *Syncer) LoadCache() error {
	if s.cfg.CachePath == "" {
		return nil
	}
	b, err := os.ReadFile(s.cfg.CachePath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var cr cachedRelease
	if err := json.Unmarshal(b, &cr); err != nil {
		return err
	}
	doc, err := vane.Parse([]byte(cr.DocumentJSON), nil)
	if err != nil {
		return err
	}
	if err := s.flags.Update(doc); err != nil {
		return err
	}
	s.version.Store(cr.Version)
	return nil
}

// pollGrace is how much longer than its wait a poll may take.
const pollGrace = 5 * time.Second

// minPoll is how long after a poll the next one follows, at least, when it
// brought nothing: an answer that comes too soon must not make Run spin.
const minPoll = time.Second

// SyncOnce performs a single poll iteration and applies any newer release.
func (s *Syncer) SyncOnce(ctx context.Context) (bool, error) {
	// The poll says how long it may take. mast ends a call that does not
	// after 10 seconds, and one over a connection that died unnoticed would
	// never end.
	pollCtx, cancel := context.WithTimeout(ctx, time.Duration(s.cfg.PollSeconds)*time.Second+pollGrace)
	defer cancel()
	resp, err := s.client.Flags.PollRelease(pollCtx, &mastv1.PollReleaseRequest{
		AppId:        s.cfg.AppID,
		Env:          s.cfg.Env,
		SinceVersion: s.version.Load(),
		WaitSeconds:  s.cfg.PollSeconds,
		KilledFlags:  s.killed(),
		TakesKills:   true,
	})
	if err != nil {
		return false, err
	}
	if s.off != resp.GetAppDisabled() {
		if s.off = !s.off; s.off {
			s.logger().WarnContext(ctx, "the app is turned off at mast; its flags stay as they are, but for those that are killed", slog.String("app", s.cfg.AppID))
		} else {
			s.logger().InfoContext(ctx, "the app is turned on again at mast", slog.String("app", s.cfg.AppID))
		}
	}
	if s.off || !resp.GetChanged() {
		return s.kill(resp.GetKilledFlags())
	}
	if resp.GetRelease() == nil {
		return false, nil
	}
	rel := resp.GetRelease()
	doc, err := vane.Parse([]byte(rel.GetDocumentJson()), nil)
	if err != nil {
		s.report(ctx, s.version.Load(), rel.GetVersion(), err.Error())
		return false, err
	}
	if err := s.flags.Update(doc); err != nil {
		s.report(ctx, s.version.Load(), rel.GetVersion(), err.Error())
		return false, err
	}
	s.version.Store(rel.GetVersion())
	s.told = nil
	_ = s.writeCache(rel.GetVersion(), rel.GetDocumentJson())
	s.report(ctx, rel.GetVersion(), 0, "")
	return true, nil
}

// killed returns the flags that are killed here, and those that mast said are
// but that are not here.
func (s *Syncer) killed() []string {
	out := slices.Clone(s.told)
	for key, f := range s.flags.Document().Flags {
		if f.Killed && !slices.Contains(out, key) {
			out = append(out, key)
		}
	}
	return out
}

// kill kills the flags at keys, as far as they are here. The version stays: mast
// has a newer release later.
func (s *Syncer) kill(keys []string) (bool, error) {
	if len(keys) == 0 {
		return false, nil
	}
	doc := s.flags.Document()
	doc.Flags = maps.Clone(doc.Flags)
	changed := false
	for _, key := range keys {
		if f, ok := doc.Flags[key]; ok && !f.Killed {
			f.Killed, changed = true, true
			doc.Flags[key] = f
		}
	}
	if changed {
		if err := s.flags.Update(doc); err != nil {
			return false, err
		}
		if raw, err := json.Marshal(doc); err == nil {
			_ = s.writeCache(s.version.Load(), string(raw))
		}
	}
	s.told = keys
	return changed, nil
}

func (s *Syncer) logger() *slog.Logger { return cmp.Or(s.cfg.Logger, slog.Default()) }

// Run loads any local cache and continuously long-polls mast until ctx ends.
// Fits srv.Worker directly.
func (s *Syncer) Run(ctx context.Context) error {
	_ = s.LoadCache()
	log := s.logger()
	for ctx.Err() == nil {
		start := time.Now()
		changed, err := s.SyncOnce(ctx)
		switch {
		case err == nil && !changed:
			// mast lists the instances it hears from, so this one says that
			// it is still there. A release that it took it has reported.
			s.report(ctx, s.version.Load(), 0, "")
			resil.Sleep(ctx, minPoll-time.Since(start))
		case err != nil && ctx.Err() == nil:
			log.WarnContext(ctx, "mast flag sync failed; retrying", slog.Any("error", err))
			resil.Sleep(ctx, s.cfg.RetryDelay)
		}
	}
	return nil
}

func (s *Syncer) writeCache(ver int64, raw string) error {
	if s.cfg.CachePath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.cfg.CachePath), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(cachedRelease{Version: ver, DocumentJSON: raw})
	if err != nil {
		return err
	}
	tmp := s.cfg.CachePath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.cfg.CachePath)
}

func (s *Syncer) report(ctx context.Context, applied, rejected int64, reason string) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _ = s.client.Flags.ReportInstance(rctx, &mastv1.ReportInstanceRequest{
		AppId:           s.cfg.AppID,
		Env:             s.cfg.Env,
		InstanceId:      s.cfg.InstanceID,
		Service:         s.cfg.Service,
		AppliedVersion:  applied,
		RejectedVersion: rejected,
		RejectReason:    reason,
		SdkVersion:      s.cfg.SDKVersion,
		TakesKills:      true,
	})
}
