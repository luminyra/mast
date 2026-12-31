package flags_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luminyra/errs"
	"github.com/luminyra/mast/event"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/domain/fault"
	domain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/mast/internal/testkit/memory"
	"github.com/luminyra/vane"
	"github.com/luminyra/wake"
)

type recAudit struct {
	mu     sync.Mutex
	events []appflags.AuditEvent
}

func (a *recAudit) Record(_ context.Context, e appflags.AuditEvent) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, e)
	return nil
}

func (a *recAudit) Query(_ context.Context, _ string, _ wake.Query) (wake.Page, error) {
	return wake.Page{}, nil
}

// recPub records what is published, in order.
type recPub struct{ events []any }

func (p *recPub) PublishRelease(_ context.Context, d event.ReleasePublishedData) error {
	p.events = append(p.events, d)
	return nil
}

func (p *recPub) PublishFlagKilled(_ context.Context, d event.FlagKilledData) error {
	p.events = append(p.events, d)
	return nil
}

func TestFlagsWorkflowAndLongPoll(t *testing.T) {
	ctx := context.Background()
	store := memory.NewFlags()
	audit := &recAudit{}
	pub := &recPub{}
	svc := appflags.New(store, audit, pub, nil)

	docV1 := `{"flags":{"new-editor":{"default":"off","rules":[{"id":"staff","roles":["staff"],"serve":"on"}]}}}`
	if _, err := svc.PutDraft(ctx, "app1", "prod", docV1, 0, 0, appflags.Actor{Kind: "user", ID: "ada"}); err != nil {
		t.Fatalf("PutDraft: %v", err)
	}
	baseVer, diff, err := svc.DiffDraft(ctx, "app1", "prod")
	if err != nil || baseVer != 0 || len(diff) != 1 {
		t.Fatalf("DiffDraft = (%d, %v, %v)", baseVer, diff, err)
	}

	rel1, err := svc.PublishRelease(ctx, "app1", "prod", appflags.Publication{Comment: "initial", DraftRevision: 1}, appflags.Actor{Kind: "user", ID: "ada"})
	if err != nil || rel1.Version != 1 {
		t.Fatalf("PublishRelease v1 = (%+v, %v)", rel1, err)
	}

	// Evaluate for staff user -> on.
	ev, err := svc.Evaluate(ctx, "app1", "prod", "new-editor", vane.Context{Subject: "u1", Roles: []string{"staff"}}, false, "")
	if err != nil || ev.Evaluation.Variant != "on" || ev.ReleaseVersion != 1 {
		t.Fatalf("Evaluate = (%+v, %v)", ev, err)
	}

	// Start long-poll waiting for v2 while another goroutine kills the flag.
	pollDone := make(chan struct{})
	var polled domain.Release
	var changed bool
	var pollErr error
	go func() {
		defer close(pollDone)
		polled, changed, pollErr = poll(ctx, svc, "app1", 1, 5*time.Second)
	}()
	time.Sleep(30 * time.Millisecond)

	rel2, err := svc.KillFlag(ctx, "app1", "prod", "new-editor", true, "bug", appflags.Actor{Kind: "user", ID: "ada"})
	if err != nil || rel2.Version != 2 {
		t.Fatalf("KillFlag = (%+v, %v)", rel2, err)
	}
	<-pollDone
	if pollErr != nil || !changed || polled.Version != 2 {
		t.Fatalf("PollRelease = (%+v, %v, %v)", polled, changed, pollErr)
	}

	// Snapshot hides killed flags.
	snap, err := svc.Snapshot(ctx, "app1", "prod", vane.Context{Subject: "u1", Roles: []string{"staff"}})
	if err != nil || len(snap.Flags) != 0 || snap.ETag == "" {
		t.Fatalf("Snapshot after kill = (%+v, %v)", snap, err)
	}

	// Restore -> v3.
	rel3, err := svc.KillFlag(ctx, "app1", "prod", "new-editor", false, "", appflags.Actor{Kind: "user", ID: "ada"})
	if err != nil || rel3.Version != 3 {
		t.Fatalf("KillFlag = (%+v, %v)", rel3, err)
	}
	snap3, err := svc.Snapshot(ctx, "app1", "prod", vane.Context{Subject: "u1", Roles: []string{"staff"}})
	if err != nil || len(snap3.Flags) != 1 {
		t.Fatalf("Snapshot once restored = (%+v, %v)", snap3, err)
	}

	if _, err := svc.ReportInstance(ctx, domain.InstanceStatus{AppID: "app1", Env: "prod", InstanceID: "pod-1", Service: "checkout", AppliedVersion: 3}); err != nil {
		t.Fatalf("ReportInstance: %v", err)
	}
	insts, err := svc.ListInstances(ctx, "app1", "prod")
	if err != nil || len(insts) != 1 || insts[0].AppliedVersion != 3 {
		t.Fatalf("ListInstances = (%+v, %v)", insts, err)
	}
}

func conflict(err error) bool {
	code, _ := errs.Code.From(err)
	return code == fault.CodeConflict
}

// What a draft and a release were made from is checked when they are
// written: a kill switch thrown meanwhile stays, and so does somebody
// else's draft.
func TestStaleChangesConflict(t *testing.T) {
	const (
		live   = `{"flags":{"pay":{"default":"on"}}}`
		edited = `{"flags":{"pay":{"default":"on"},"banner":{"default":"on"}}}`
		killed = `{"flags":{"pay":{"default":"on","killed":true},"banner":{"default":"on"}}}`
	)
	ctx := t.Context()
	store := memory.NewFlags()
	svc := appflags.New(store, nil, nil, nil)
	publish := func(p appflags.Publication) error {
		_, err := svc.PublishRelease(ctx, "shop", "prod", p, appflags.Actor{})
		return err
	}
	save := func(doc string, base, revision int64) (domain.Draft, error) {
		return svc.PutDraft(ctx, "shop", "prod", doc, base, revision, appflags.Actor{})
	}
	if err := publish(appflags.Publication{DocumentJSON: live}); err != nil {
		t.Fatal(err)
	}
	draft, err := save(edited, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.KillFlag(ctx, "shop", "prod", "pay", true, "", appflags.Actor{}); err != nil {
		t.Fatal(err)
	}

	for name, p := range map[string]appflags.Publication{
		"draft, base as saved":     {BaseVersion: 1, DraftRevision: draft.Revision},
		"draft, base as it is now": {BaseVersion: 2, DraftRevision: draft.Revision},
		"document, no base":        {DocumentJSON: edited},
		"document, old base":       {DocumentJSON: edited, BaseVersion: 1, DraftRevision: draft.Revision},
		"document, other draft":    {DocumentJSON: killed, BaseVersion: 2, DraftRevision: draft.Revision + 1},
		"draft, unnamed":           {BaseVersion: 2},
	} {
		if err := publish(p); !conflict(err) {
			t.Errorf("publishing with %s = %v, want a conflict", name, err)
		}
	}
	for name, at := range map[string][2]int64{
		"no base":        {0, draft.Revision},
		"an old base":    {1, draft.Revision},
		"no draft":       {2, 0},
		"an other draft": {2, draft.Revision + 1},
	} {
		if _, err := save(killed, at[0], at[1]); !conflict(err) {
			t.Errorf("saving over %s = %v, want a conflict", name, err)
		}
	}
	if _, err := svc.DiscardDraft(ctx, "shop", "prod", draft.Revision+1, appflags.Actor{}); !conflict(err) {
		t.Errorf("discarding another draft = %v, want a conflict", err)
	}
	if rel, _ := svc.GetRelease(ctx, "shop", "prod", 0); rel.Version != 2 || !rel.Document.Flags["pay"].Killed {
		t.Fatalf("live = %+v, want v2 with pay killed", rel)
	}

	// A document of its own leaves the draft alone.
	if err := publish(appflags.Publication{DocumentJSON: killed, BaseVersion: 2}); err != nil {
		t.Fatal(err)
	}
	if d, _ := svc.GetDraft(ctx, "shop", "prod"); d.Revision != draft.Revision {
		t.Errorf("draft = %+v, want it untouched", d)
	}
	// Reloaded and saved again, the draft goes out.
	draft, err = save(killed, 3, draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if err := publish(appflags.Publication{BaseVersion: 3, DraftRevision: draft.Revision}); err != nil {
		t.Fatal(err)
	}
	if d, _ := svc.GetDraft(ctx, "shop", "prod"); d.Revision != 0 {
		t.Errorf("draft = %+v, want none", d)
	}
}

type countingStore struct {
	*memory.Flags
	documents int
}

func (s *countingStore) GetRelease(ctx context.Context, app, env string, v int64) (domain.Release, bool, error) {
	s.documents++
	return s.Flags.GetRelease(ctx, app, env, v)
}

// A release is read and compiled once, and the next one takes its place at
// once. Waiting for one reads no document at all.
func TestReleasesAreReadOnce(t *testing.T) {
	ctx := t.Context()
	store := &countingStore{Flags: memory.NewFlags()}
	svc := appflags.New(store, nil, nil, nil)
	on := func() bool {
		t.Helper()
		snap, err := svc.Snapshot(ctx, "shop", "prod", vane.Context{Subject: "u1"})
		if err != nil {
			t.Fatal(err)
		}
		ev, err := svc.Evaluate(ctx, "shop", "prod", "pay", vane.Context{Subject: "u1"}, false, "")
		if err != nil || ev.ReleaseVersion != snap.ReleaseVersion {
			t.Fatalf("Evaluate = %+v, %v, want release %d", ev, err, snap.ReleaseVersion)
		}
		return snap.Flags["pay"].Value == true && ev.Evaluation.Value == true
	}
	if on() {
		t.Error("pay is on before the first release")
	}
	if _, err := svc.PublishRelease(ctx, "shop", "prod", appflags.Publication{DocumentJSON: `{"flags":{"pay":{"default":"on"}}}`}, appflags.Actor{}); err != nil {
		t.Fatal(err)
	}
	store.documents = 0
	for range 10 {
		if !on() {
			t.Fatal("pay is off")
		}
		if _, changed, err := poll(ctx, svc, "shop", 1, time.Nanosecond); changed || err != nil {
			t.Fatalf("PollRelease = %v, %v", changed, err)
		}
	}
	if store.documents != 1 {
		t.Errorf("the document was read %d times, want once", store.documents)
	}
	if _, err := svc.KillFlag(ctx, "shop", "prod", "pay", true, "", appflags.Actor{}); err != nil {
		t.Fatal(err)
	}
	if on() {
		t.Error("pay is on once killed")
	}
	if rel, changed, err := poll(ctx, svc, "shop", 1, time.Nanosecond); !changed || err != nil || rel.Version != 2 || !rel.Document.Flags["pay"].Killed {
		t.Errorf("PollRelease = %+v, %v, %v", rel, changed, err)
	}
}

// Publishing, killing and rolling back each audit an action of their own and
// tell of a release and the flags that are killed in it; killing tells of the
// flag first.
func TestReleasesAreToldOf(t *testing.T) {
	ctx, audit, pub := t.Context(), &recAudit{}, &recPub{}
	svc := appflags.New(memory.NewFlags(), audit, pub, nil)
	ada := appflags.Actor{Kind: "user", ID: "ada"}
	var sha [4]string
	for i, do := range []func() (domain.Release, error){
		func() (domain.Release, error) {
			return svc.PublishRelease(ctx, "shop", "prod", appflags.Publication{Comment: "first", DocumentJSON: `{"flags":{"pay":{"default":"on"}}}`}, ada)
		},
		func() (domain.Release, error) { return svc.KillFlag(ctx, "shop", "prod", "pay", true, "", ada) },
		func() (domain.Release, error) { return svc.RollbackRelease(ctx, "shop", "prod", 1, 0, 0, "", ada) },
		func() (domain.Release, error) { return svc.KillFlag(ctx, "shop", "prod", "pay", false, "", ada) },
	} {
		rel, err := do()
		if err != nil || rel.Version != int64(i+1) {
			t.Fatalf("release %d = %+v, %v", i+1, rel, err)
		}
		sha[i] = rel.SHA256
	}
	entry := func(action, resource, id, reason string, attrs map[string]any) appflags.AuditEvent {
		attrs["env"] = "prod"
		return appflags.AuditEvent{App: "shop", ActorKind: "user", ActorID: "ada", Action: action, Resource: resource, ResourceID: id, Outcome: "success", Reason: reason, Attrs: attrs}
	}
	if want := []appflags.AuditEvent{
		entry("flag.release.published", "release", "prod@v1", "first", map[string]any{"version": int64(1), "sha256": sha[0], "flag_count": 1}),
		entry("flag.killed", "flag", "pay", "kill flag pay", map[string]any{"version": int64(2), "flag_key": "pay", "killed": true, "killed_flags": []string{"pay"}}),
		entry("flag.release.rollback", "release", "prod@v3", "rollback to v1", map[string]any{"version": int64(3), "target_version": int64(1), "killed_flags": []string{"pay"}}),
		entry("flag.killed", "flag", "pay", "restore flag pay", map[string]any{"version": int64(4), "flag_key": "pay", "killed": false}),
	}; !reflect.DeepEqual(audit.events, want) {
		t.Errorf("audited %+v\nwant %+v", audit.events, want)
	}
	told := func(version int64, sha, comment string, killed ...string) event.ReleasePublishedData {
		return event.ReleasePublishedData{AppID: "shop", Env: "prod", Version: version, SHA256: sha, Comment: comment, PublishedBy: "ada", KilledFlags: killed}
	}
	if want := []any{
		told(1, sha[0], "first"),
		event.FlagKilledData{AppID: "shop", Env: "prod", FlagKey: "pay", Killed: true, Version: 2, Actor: "ada"},
		told(2, sha[1], "kill flag pay", "pay"),
		told(3, sha[1], "rollback to v1", "pay"),
		event.FlagKilledData{AppID: "shop", Env: "prod", FlagKey: "pay", Version: 4, Actor: "ada"},
		told(4, sha[0], "restore flag pay"),
	}; !reflect.DeepEqual(pub.events, want) {
		t.Errorf("published %+v\nwant %+v", pub.events, want)
	}
}

// The server gives a call that has no deadline one of 10 seconds, less than
// backends wait by default. A poll that brings nothing new must still be
// answered, not time out.
func TestPollReleaseAnswersWithinItsDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		svc := appflags.New(memory.NewFlags(), nil, nil, nil)
		for limit, want := range map[time.Duration]time.Duration{
			10 * time.Second:       9500 * time.Millisecond,
			time.Minute:            25 * time.Second, // as long as asked
			200 * time.Millisecond: 0,
		} {
			ctx, cancel := context.WithTimeout(t.Context(), limit)
			start := time.Now()
			_, changed, err := poll(ctx, svc, "shop", 0, 25*time.Second)
			if took := time.Since(start); changed || err != nil || took != want {
				t.Errorf("with %s: %v, %v after %s, want no change after %s", limit, changed, err, took, want)
			}
			cancel()
		}
	})
}

func TestEndPollsAnswersThoseThatWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		svc := appflags.New(memory.NewFlags(), nil, nil, nil)
		start := time.Now()
		time.AfterFunc(time.Second, func() { _ = svc.EndPolls(t.Context()) })
		_, changed, err := poll(t.Context(), svc, "shop", 0, 25*time.Second)
		if took := time.Since(start); changed || err != nil || took != time.Second {
			t.Errorf("one that waits: %v, %v after %s, want no change after 1s", changed, err, took)
		}
		_, _, err = poll(t.Context(), svc, "shop", 0, 25*time.Second)
		if code, _ := errs.Code.From(err); code != fault.CodeUnavailable || time.Since(start) != time.Second {
			t.Errorf("one after: %v after %s, want it refused at once", err, time.Since(start))
		}
	})
}

// awayStore is a store whose database can be away.
type awayStore struct {
	appflags.Store
	away       bool
	hangs      bool // when it is asked, until the request ends
	asked      int
	unreadable int64 // a version
	badDraft   bool
}

func (s *awayStore) GetDraft(ctx context.Context, app, env string) (domain.Draft, bool, error) {
	d, ok, err := s.Store.GetDraft(ctx, app, env)
	if s.badDraft && ok {
		d.Document, d.RawJSON, d.Unreadable, err = vane.Document{}, "", true, domain.ErrUnreadable
	}
	return d, ok, err
}

func (s *awayStore) spoil(r domain.Release) domain.Release {
	if r.Unreadable = r.Version > 0 && r.Version == s.unreadable; r.Unreadable {
		r.Document, r.RawJSON = vane.Document{}, ""
	}
	return r
}

func (s *awayStore) GetRelease(ctx context.Context, app, env string, version int64) (domain.Release, bool, error) {
	r, ok, err := s.Store.GetRelease(ctx, app, env, version)
	if r = s.spoil(r); r.Unreadable {
		err = domain.ErrUnreadable
	}
	return r, ok, err
}

func (s *awayStore) ListReleases(ctx context.Context, app, env string, before int64, limit int) ([]domain.Release, error) {
	list, err := s.Store.ListReleases(ctx, app, env, before, limit)
	for i := range list {
		list[i] = s.spoil(list[i])
	}
	return list, err
}

func (s *awayStore) Latest(ctx context.Context, app, env string) (appflags.Latest, error) {
	s.asked++
	if s.hangs {
		<-ctx.Done()
		return appflags.Latest{}, ctx.Err()
	}
	if s.away {
		return appflags.Latest{}, errors.New("the database is away")
	}
	return s.Store.Latest(ctx, app, env)
}

// While the database is away, flags are what they were. An environment that
// was not served before is an error, and not one without flags; and a backend
// that polls is not given a release from memory.
func TestFlagsStayWithoutTheDatabase(t *testing.T) {
	store := &awayStore{Store: memory.NewFlags()}
	svc := appflags.New(store, nil, nil, nil)
	for _, env := range []string{"prod", "dev"} {
		if _, err := svc.PublishRelease(t.Context(), "shop", env, appflags.Publication{DocumentJSON: `{"flags":{"pay":{"default":"on"}}}`}, appflags.Actor{}); err != nil {
			t.Fatal(err)
		}
	}
	before, err := svc.Snapshot(t.Context(), "shop", "prod", vane.Context{Subject: "u"})
	if err != nil {
		t.Fatal(err)
	}
	store.away = true
	got, err := svc.Snapshot(t.Context(), "shop", "prod", vane.Context{Subject: "u"})
	if err != nil || got.ETag != before.ETag || len(got.Flags) != 1 {
		t.Errorf("prod = %+v, %v, want %+v", got, err, before)
	}
	if r, err := svc.Evaluate(t.Context(), "shop", "prod", "pay", vane.Context{Subject: "u"}, false, ""); err != nil || r.ValueJSON != "true" {
		t.Errorf("pay = %+v, %v", r, err)
	}
	if got, err := svc.Snapshot(t.Context(), "shop", "dev", vane.Context{Subject: "u"}); err == nil {
		t.Errorf("dev = %+v, want an error", got)
	}
	if _, changed, err := poll(t.Context(), svc, "shop", 0, time.Nanosecond); err == nil || changed {
		t.Errorf("a poll = %v, %v, want an error", changed, err)
	}
}

// poll is a poll of a backend in prod that may have releases.
func poll(ctx context.Context, svc *appflags.Service, app string, since int64, wait time.Duration) (domain.Release, bool, error) {
	p, err := svc.PollRelease(ctx, app, "prod", appflags.Poll{Since: since, Wait: wait})
	return p.Release, p.Changed, err
}

// A release that cannot be read is told of as long as it is not served, with an
// error in the log, and no longer once it can be.
func TestAnUnreadableRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var log bytes.Buffer
		store := &awayStore{Store: memory.NewFlags()}
		svc := appflags.New(store, nil, nil, nil)
		svc.Logger = slog.New(slog.NewTextHandler(&log, nil))
		publish := func(env string, base int64, def string) {
			t.Helper()
			if _, err := svc.PublishRelease(t.Context(), "shop", env, appflags.Publication{BaseVersion: base, DocumentJSON: `{"flags":{"pay":{"default":"` + def + `"}}}`}, appflags.Actor{}); err != nil {
				t.Fatal(err)
			}
		}
		pay := func(env, want string) {
			t.Helper()
			r, err := svc.Evaluate(t.Context(), "shop", env, "pay", vane.Context{Subject: "u"}, false, "")
			if got := r.ValueJSON; got != want || (err != nil) != (want == "") {
				t.Errorf("pay in %s = %q, %v, want %q", env, got, err, want)
			}
		}
		publish("prod", 0, "on")
		pay("prod", "true")
		publish("prod", 1, "off")
		publish("dev", 0, "on")
		publish("dev", 1, "off")
		publish("test", 0, "on")
		store.unreadable = 2
		pay("prod", "true")
		pay("dev", "true") // Though it was not served before.
		time.Sleep(5 * time.Second)
		pay("prod", "true")
		got := svc.Stale("shop")
		if len(got) != 2 || got[1].Env != "prod" || got[1].InUse != 1 || got[1].Unreadable != 2 || time.Since(got[1].Since) != 5*time.Second || got[0].InUse != 1 {
			t.Errorf("stale = %+v", got)
		}
		if n := strings.Count(log.String(), "level=ERROR"); n != 2 {
			t.Errorf("%d errors in the log: %s", n, &log)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		store.unreadable = 0
		go func() { _ = svc.CatchUp(ctx) }()
		time.Sleep(3 * time.Second) // Nobody asks meanwhile.
		synctest.Wait()
		if got := svc.Stale(""); len(got) != 0 || !strings.Contains(log.String(), "served again") {
			t.Errorf("stale = %+v after it can be read", got)
		}
		pay("prod", "false")
	})
}

// A database that hangs holds up a request now and then, and not each.
func TestAHangingDatabase(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &awayStore{Store: memory.NewFlags()}
		svc := appflags.New(store, nil, nil, nil)
		if _, err := svc.PublishRelease(t.Context(), "shop", "prod", appflags.Publication{DocumentJSON: `{"flags":{}}`}, appflags.Actor{}); err != nil {
			t.Fatal(err)
		}
		snapshot := func() {
			t.Helper()
			if _, err := svc.Snapshot(t.Context(), "shop", "prod", vane.Context{}); err != nil {
				t.Error(err)
			}
		}
		snapshot()
		store.hangs, store.asked = true, 0
		begin := time.Now()
		snapshot()
		for range 100 {
			snapshot()
		}
		if took := time.Since(begin); store.asked != 1 || took != 2*time.Second {
			t.Errorf("101 requests asked %d times and took %s", store.asked, took)
		}
		time.Sleep(2 * time.Second)
		snapshot()
		if store.asked != 2 {
			t.Errorf("asked %d times, want again after 2 seconds", store.asked)
		}
	})
}

// broken is an environment whose latest release, v2, cannot be read. v1 has the
// flags pay and search on; v2, as far as the database can tell, has search
// killed, and chat besides.
func broken(t *testing.T) (*awayStore, *appflags.Service, *recAudit) {
	t.Helper()
	store, audit := &awayStore{Store: memory.NewFlags()}, &recAudit{}
	svc := appflags.New(store, audit, nil, nil)
	for i, doc := range []string{
		`{"flags":{"pay":{"default":"on"},"search":{"default":"on"}}}`,
		`{"flags":{"pay":{"default":"on"},"search":{"default":"on","killed":true},"chat":{"default":"on"}}}`,
	} {
		if _, err := svc.PublishRelease(t.Context(), "shop", "prod", appflags.Publication{BaseVersion: int64(i), DocumentJSON: doc}, appflags.Actor{}); err != nil {
			t.Fatal(err)
		}
	}
	store.unreadable = 2
	return store, svc, audit
}

// killedNow are the flags that are killed for whoever asks, by the evaluation, by
// a backend with v1 and by the release in use, which must agree.
func killedNow(t *testing.T, svc *appflags.Service, since int64) (int64, []string) {
	t.Helper()
	rel, err := svc.GetRelease(t.Context(), "shop", "prod", 0)
	if err != nil {
		t.Fatal(err)
	}
	killed := domain.KilledFlags(rel.Document)
	for key := range rel.Document.Flags {
		r, err := svc.Evaluate(t.Context(), "shop", "prod", key, vane.Context{Subject: "u"}, false, "")
		if err != nil || (r.Evaluation.Reason == vane.ReasonKilled) != slices.Contains(killed, key) {
			t.Errorf("%s = %+v, %v, with %v killed", key, r, err, killed)
		}
	}
	p, err := svc.PollRelease(t.Context(), "shop", "prod", appflags.Poll{Since: since, TakesKills: true, Wait: time.Nanosecond})
	if err != nil {
		t.Fatal(err)
	}
	told := p.Killed
	if p.Changed {
		told = domain.KilledFlags(p.Release.Document)
	}
	for _, key := range killed {
		if !slices.Contains(told, key) {
			t.Errorf("a backend with v%d hears of %v, want %v", since, told, killed)
		}
	}
	return rel.Version, killed
}

func TestKillingBesideAnUnreadableRelease(t *testing.T) {
	store, svc, audit := broken(t)
	ctx := t.Context()
	is := func(what string, since, version int64, want ...string) {
		t.Helper()
		if v, got := killedNow(t, svc, since); v != version || !slices.Equal(got, want) {
			t.Errorf("%s: v%d with %v killed, want v%d with %v", what, v, got, version, want)
		}
	}
	// What the unreadable release kills is killed, without anybody doing more.
	is("at first", 1, 1, "search")
	rel, err := svc.KillFlag(ctx, "shop", "prod", "pay", true, "it burns", appflags.Actor{Kind: "user", ID: "u-1"})
	if err != nil || rel.Version != 1 {
		t.Fatalf("killing = %+v, %v", rel, err)
	}
	is("killed", 1, 1, "pay", "search")
	is("killed, for a backend that reads v2", 2, 1, "pay", "search")
	if e := audit.events[len(audit.events)-1]; e.Action != "flag.killed" || e.ActorID != "u-1" || e.Reason != "it burns" || e.Attrs["unreadable_version"] != int64(2) || e.Attrs["version"] != nil {
		t.Errorf("audited %+v", e)
	}
	// A flag that v2 alone has can be killed for those who read it; a slip cannot.
	if _, err := svc.KillFlag(ctx, "shop", "prod", "chat", true, "", appflags.Actor{}); err != nil {
		t.Error(err)
	}
	if _, err := svc.KillFlag(ctx, "shop", "prod", "pya", true, "", appflags.Actor{}); code(err) != fault.CodeNotFound {
		t.Errorf("a flag that nobody has = %v", err)
	}
	// All else is refused, and says how to go on.
	for what, err := range map[string]error{
		"restoring":                   second(svc.KillFlag(ctx, "shop", "prod", "pay", false, "", appflags.Actor{})),
		"publishing":                  second(svc.PublishRelease(ctx, "shop", "prod", appflags.Publication{BaseVersion: 1, DocumentJSON: `{"flags":{}}`}, appflags.Actor{})),
		"a draft":                     second(svc.PutDraft(ctx, "shop", "prod", `{"flags":{}}`, 1, 0, appflags.Actor{})),
		"rolling back without a word": second(svc.RollbackRelease(ctx, "shop", "prod", 1, 0, 0, "", appflags.Actor{})),
	} {
		if code(err) != fault.CodePrecondition || !strings.Contains(err.Error(), "roll back to v1") || !strings.Contains(err.Error(), "v2") {
			t.Errorf("%s = %v", what, err)
		}
	}
	if _, err := svc.RollbackRelease(ctx, "shop", "prod", 1, 3, 0, "", appflags.Actor{}); code(err) != fault.CodeConflict {
		t.Errorf("over another version = %v", err)
	}
	if _, err := svc.RollbackRelease(ctx, "shop", "prod", 2, 2, 0, "", appflags.Actor{}); code(err) != fault.CodePrecondition {
		t.Errorf("back to what cannot be read = %v", err)
	}

	// Rolled back, all that was killed anywhere is so in the new release.
	rel, err = svc.RollbackRelease(ctx, "shop", "prod", 1, 2, 0, "", appflags.Actor{})
	if err != nil || rel.Version != 3 || !slices.Equal(domain.KilledFlags(rel.Document), []string{"pay", "search"}) {
		t.Fatalf("rolled back = %+v, %v", rel, err)
	}
	if e := audit.events[len(audit.events)-1]; e.Action != "flag.release.rollback" || e.Attrs["unreadable_version"] != int64(2) || e.Attrs["target_version"] != int64(1) {
		t.Errorf("audited %+v", e)
	}
	is("rolled back", 1, 3, "pay", "search")
	// chat is not in it, and still killed once it comes back.
	rel, err = svc.PublishRelease(ctx, "shop", "prod", appflags.Publication{BaseVersion: 3, DocumentJSON: `{"flags":{"pay":{"default":"on"},"chat":{"default":"on"}}}`}, appflags.Actor{})
	if err != nil || !slices.Equal(domain.KilledFlags(rel.Document), []string{"chat", "pay"}) {
		t.Errorf("published = %+v, %v", rel, err)
	}
	// Restored, they are, once and for all.
	for _, key := range []string{"chat", "pay"} {
		if _, err := svc.KillFlag(ctx, "shop", "prod", key, false, "", appflags.Actor{}); err != nil {
			t.Error(err)
		}
	}
	is("restored", 4, 6)
	if at, _ := store.Latest(ctx, "shop", "prod"); len(at.Kills) != 0 {
		t.Errorf("kills left: %v", at.Kills)
	}
}

// Read again, the release holds, and so do the kills beside it, for backends
// that have it already too, until somebody restores the flags.
func TestKillsOutliveTheRepair(t *testing.T) {
	store, svc, _ := broken(t)
	ctx := t.Context()
	for _, key := range []string{"pay", "chat"} {
		if _, err := svc.KillFlag(ctx, "shop", "prod", key, true, "", appflags.Actor{}); err != nil {
			t.Fatal(err)
		}
	}
	store.unreadable = 0
	for _, since := range []int64{1, 2} {
		if v, got := killedNow(t, svc, since); v != 2 || !slices.Equal(got, []string{"chat", "pay", "search"}) {
			t.Errorf("for a backend with v%d: v%d with %v killed", since, v, got)
		}
	}
	// A backend that was told is not told over and over.
	if p, err := svc.PollRelease(ctx, "shop", "prod", appflags.Poll{Since: 2, TakesKills: true, Killed: []string{"chat", "pay", "search"}, Wait: time.Nanosecond}); err != nil || p.Changed || p.Killed != nil {
		t.Errorf("told again: %+v, %v", p, err)
	}
	// Publishing over it does not open them, and restoring one leaves the others.
	rel, err := svc.PublishRelease(ctx, "shop", "prod", appflags.Publication{BaseVersion: 2, DocumentJSON: `{"flags":{"pay":{"default":"on"},"chat":{"default":"on"},"search":{"default":"on"}}}`}, appflags.Actor{})
	if err != nil || len(domain.KilledFlags(rel.Document)) != 3 {
		t.Errorf("published = %+v, %v", rel, err)
	}
	if _, err := svc.KillFlag(ctx, "shop", "prod", "pay", false, "", appflags.Actor{}); err != nil {
		t.Fatal(err)
	}
	if v, got := killedNow(t, svc, 3); v != 4 || !slices.Equal(got, []string{"chat", "search"}) {
		t.Errorf("restored: v%d with %v killed", v, got)
	}
}

// Without a release that can be read there are no flags to serve, and a kill
// still reaches backends that have some.
func TestNoReadableRelease(t *testing.T) {
	store := &awayStore{Store: memory.NewFlags()}
	svc := appflags.New(store, nil, nil, nil)
	ctx := t.Context()
	if _, err := svc.PublishRelease(ctx, "shop", "prod", appflags.Publication{DocumentJSON: `{"flags":{"pay":{"default":"on"}}}`}, appflags.Actor{}); err != nil {
		t.Fatal(err)
	}
	store.unreadable = 1
	if _, err := svc.Snapshot(ctx, "shop", "prod", vane.Context{}); code(err) != fault.CodeUnavailable {
		t.Errorf("a snapshot = %v, want an error and not one without flags", err)
	}
	if _, err := svc.KillFlag(ctx, "shop", "prod", "pay", true, "", appflags.Actor{}); err != nil {
		t.Fatal(err)
	}
	if p, err := svc.PollRelease(ctx, "shop", "prod", appflags.Poll{Since: 1, TakesKills: true, Wait: time.Nanosecond}); err != nil || p.Changed || !slices.Equal(p.Killed, []string{"pay"}) {
		t.Errorf("a poll = %+v, %v", p, err)
	}
	if _, err := svc.PublishRelease(ctx, "shop", "prod", appflags.Publication{DocumentJSON: `{"flags":{}}`}, appflags.Actor{}); code(err) != fault.CodePrecondition || !strings.Contains(err.Error(), "run a mast that can read v1") {
		t.Errorf("publishing = %v", err)
	}
}

// A backend that does not know of kills beside a release is told nothing of
// them, and waits as long as it asked to.
func TestAnOldBackendWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, svc, _ := broken(t)
		if _, err := svc.KillFlag(t.Context(), "shop", "prod", "pay", true, "", appflags.Actor{}); err != nil {
			t.Fatal(err)
		}
		for _, unreadable := range []int64{2, 0} {
			store.unreadable = unreadable
			begin := time.Now()
			p, err := svc.PollRelease(t.Context(), "shop", "prod", appflags.Poll{Since: 2, Wait: 10 * time.Second})
			if took := time.Since(begin); err != nil || p.Changed || p.Killed != nil || took != 10*time.Second {
				t.Errorf("with v%d unreadable: %+v, %v after %s", unreadable, p, err, took)
			}
		}
		// What to do for it is told: killing the flag again makes a release.
		rel, err := svc.GetRelease(t.Context(), "shop", "prod", 0)
		if err != nil || !slices.Equal(rel.KilledBeside, []string{"pay"}) {
			t.Errorf("in use = %+v, %v", rel, err)
		}
		if _, err := svc.KillFlag(t.Context(), "shop", "prod", "pay", true, "", appflags.Actor{}); err != nil {
			t.Fatal(err)
		}
		p, err := svc.PollRelease(t.Context(), "shop", "prod", appflags.Poll{Since: 2})
		if err != nil || !p.Changed || !p.Release.Document.Flags["pay"].Killed {
			t.Errorf("after killing it again: %+v, %v", p, err)
		}
		if rel, err := svc.GetRelease(t.Context(), "shop", "prod", 0); err != nil || rel.Version != 3 || rel.KilledBeside != nil {
			t.Errorf("in use = %+v, %v", rel, err)
		}
	})
}

// The flags of a release that cannot be read are told, for them to be killed.
func TestFlagsOfAnUnreadableRelease(t *testing.T) {
	_, svc, _ := broken(t)
	flags := func() []domain.ReleasedFlag {
		t.Helper()
		rel, err := svc.GetRelease(t.Context(), "shop", "prod", 2)
		if err != nil || !rel.Unreadable {
			t.Fatalf("v2 = %+v, %v", rel, err)
		}
		return rel.Flags
	}
	if got := flags(); !slices.Equal(got, []domain.ReleasedFlag{{Key: "chat"}, {Key: "pay"}, {Key: "search", Killed: true}}) {
		t.Errorf("flags = %+v", got)
	}
	if _, err := svc.KillFlag(t.Context(), "shop", "prod", "chat", true, "", appflags.Actor{}); err != nil {
		t.Fatal(err)
	}
	if got := flags(); !got[0].Killed || got[1].Killed {
		t.Errorf("flags = %+v after killing chat", got)
	}
}

// A draft that cannot be read holds up nothing but itself, and is discarded
// like any other.
func TestAnUnreadableDraft(t *testing.T) {
	store := &awayStore{Store: memory.NewFlags()}
	svc := appflags.New(store, nil, nil, nil)
	ctx := t.Context()
	const doc = `{"flags":{"pay":{"default":"on"}}}`
	if _, err := svc.PublishRelease(ctx, "shop", "prod", appflags.Publication{DocumentJSON: doc}, appflags.Actor{}); err != nil {
		t.Fatal(err)
	}
	saved, err := svc.PutDraft(ctx, "shop", "prod", `{"flags":{}}`, 1, 0, appflags.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	store.badDraft = true
	d, err := svc.GetDraft(ctx, "shop", "prod")
	if err != nil || !d.Unreadable || d.Revision != saved.Revision || d.RawJSON != "" {
		t.Errorf("the draft = %+v, %v", d, err)
	}
	if got, err := svc.Unread(ctx, "shop"); err != nil || len(got) != 1 || got[0].String() != "the draft of prod" {
		t.Errorf("unread = %+v, %v", got, err)
	}
	for what, err := range map[string]error{
		"publishing": second(svc.PublishRelease(ctx, "shop", "prod", appflags.Publication{BaseVersion: 1, DraftRevision: saved.Revision}, appflags.Actor{})),
		"drafting":   second(svc.PutDraft(ctx, "shop", "prod", doc, 1, saved.Revision, appflags.Actor{})),
		"trying":     second(svc.Evaluate(ctx, "shop", "prod", "pay", vane.Context{}, true, "")),
	} {
		if code(err) != fault.CodePrecondition || !strings.Contains(err.Error(), "discard it") {
			t.Errorf("%s = %v", what, err)
		}
	}
	for _, killed := range []bool{true, false} {
		if _, err := svc.KillFlag(ctx, "shop", "prod", "pay", killed, "", appflags.Actor{}); err != nil {
			t.Errorf("killed %v = %v", killed, err)
		}
	}
	if _, err := svc.RollbackRelease(ctx, "shop", "prod", 1, 0, 0, "", appflags.Actor{}); err != nil {
		t.Error(err)
	}
	if _, err := svc.DiscardDraft(ctx, "shop", "prod", saved.Revision+1, appflags.Actor{}); code(err) != fault.CodeConflict {
		t.Errorf("discarding another = %v", err)
	}
	if ok, err := svc.DiscardDraft(ctx, "shop", "prod", saved.Revision, appflags.Actor{}); err != nil || !ok {
		t.Errorf("discarding = %v, %v", ok, err)
	}
	if d, err := svc.GetDraft(ctx, "shop", "prod"); err != nil || d.Unreadable || d.Revision != 0 {
		t.Errorf("the draft then = %+v, %v", d, err)
	}
}

// A rollback that names the release it replaces is refused once another is the
// latest; one that names none is not.
func TestRollbackReplacesTheReleaseItNames(t *testing.T) {
	ctx := t.Context()
	svc := appflags.New(memory.NewFlags(), nil, nil, nil)
	for base := range int64(3) {
		if _, err := svc.PublishRelease(ctx, "shop", "prod", appflags.Publication{BaseVersion: base, DocumentJSON: fmt.Sprintf(`{"flags":{"pay":{"default":"on","description":"%d"}}}`, base)}, appflags.Actor{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.RollbackRelease(ctx, "shop", "prod", 1, 0, 2, "", appflags.Actor{}); code(err) != fault.CodeConflict || !strings.Contains(err.Error(), "v3") {
		t.Errorf("in place of v2 = %v, want a conflict that names v3", err)
	}
	if rel, err := svc.RollbackRelease(ctx, "shop", "prod", 1, 0, 3, "", appflags.Actor{}); err != nil || rel.Version != 4 {
		t.Errorf("in place of v3 = %+v, %v", rel, err)
	}
	if rel, err := svc.RollbackRelease(ctx, "shop", "prod", 2, 0, 0, "", appflags.Actor{}); err != nil || rel.Version != 5 {
		t.Errorf("in place of any = %+v, %v", rel, err)
	}
}

// A document that is sent along is evaluated, not what is saved or live.
func TestEvaluateADocumentThatIsNotSaved(t *testing.T) {
	ctx := t.Context()
	svc := appflags.New(memory.NewFlags(), nil, nil, nil)
	if _, err := svc.PublishRelease(ctx, "shop", "prod", appflags.Publication{DocumentJSON: `{"flags":{"pay":{"default":"on"}}}`}, appflags.Actor{}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PutDraft(ctx, "shop", "prod", `{"flags":{"pay":{"default":"off"}}}`, 1, 0, appflags.Actor{}); err != nil {
		t.Fatal(err)
	}
	r, err := svc.Evaluate(ctx, "shop", "prod", "pay", vane.Context{Subject: "u"}, true, `{"flags":{"pay":{"default":"off","killed":true}}}`)
	if err != nil || r.Evaluation.Reason != vane.ReasonKilled || r.ReleaseVersion != 0 {
		t.Errorf("Evaluate = %+v, %v, want the document's killed flag, of no release", r, err)
	}
	if _, err := svc.Evaluate(ctx, "shop", "prod", "pay", vane.Context{}, false, `{"flag":{}}`); code(err) != fault.CodeInvalidArgument {
		t.Errorf("Evaluate of no document = %v, want it refused", err)
	}
}

func second[T any](_ T, err error) error { return err }

func code(err error) string {
	c, _ := errs.Code.Outer(err)
	return c
}
