package flags

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/errs"
	"github.com/luminyra/mast/event"
	"github.com/luminyra/mast/internal/domain/fault"
	domain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/vane"
	"github.com/luminyra/wake"
)

type memStore struct {
	mu        sync.Mutex
	drafts    map[string]domain.Draft
	revision  int64
	releases  map[string][]domain.Release
	instances map[string]domain.InstanceStatus
}

func newMemStore() *memStore {
	return &memStore{
		drafts:    map[string]domain.Draft{},
		releases:  map[string][]domain.Release{},
		instances: map[string]domain.InstanceStatus{},
	}
}

func (m *memStore) Tx(ctx context.Context, _, _ string, fn func(context.Context) error) error {
	return fn(ctx)
}

func (m *memStore) GetDraft(_ context.Context, appID, env string) (domain.Draft, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.drafts[appID+":"+env]
	return d, ok, nil
}

func (m *memStore) SaveDraft(_ context.Context, d domain.Draft) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.revision++
	d.Revision = m.revision
	m.drafts[d.AppID+":"+d.Env] = d
	return d.Revision, nil
}

func (m *memStore) DeleteDraft(_ context.Context, appID, env string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := appID + ":" + env
	_, ok := m.drafts[k]
	delete(m.drafts, k)
	return ok, nil
}

func (m *memStore) LatestVersion(ctx context.Context, appID, env string) (int64, error) {
	r, _, err := m.LatestRelease(ctx, appID, env)
	return r.Version, err
}

func (m *memStore) LatestRelease(_ context.Context, appID, env string) (domain.Release, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.releases[appID+":"+env]
	if len(list) == 0 {
		return domain.Release{}, false, nil
	}
	return list[len(list)-1], true, nil
}

func (m *memStore) GetRelease(_ context.Context, appID, env string, version int64) (domain.Release, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.releases[appID+":"+env] {
		if r.Version == version {
			return r, true, nil
		}
	}
	return domain.Release{}, false, nil
}

func (m *memStore) ListReleases(_ context.Context, appID, env string, before int64, limit int) ([]domain.Release, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.releases[appID+":"+env]
	out := make([]domain.Release, 0, min(len(list), limit))
	for i := len(list) - 1; i >= 0 && len(out) < limit; i-- {
		if list[i].Version < before {
			out = append(out, list[i])
		}
	}
	return out, nil
}

func (m *memStore) CreateRelease(_ context.Context, r domain.Release) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := r.AppID + ":" + r.Env
	m.releases[k] = append(m.releases[k], r)
	return nil
}

func (m *memStore) UpsertInstance(_ context.Context, st domain.InstanceStatus) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.instances[st.AppID+":"+st.Env+":"+st.InstanceID] = st
	return nil
}

func (m *memStore) DeleteInstances(context.Context, time.Time) error { return nil }

func (m *memStore) ListInstances(_ context.Context, appID, env string, _ time.Time) ([]domain.InstanceStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.InstanceStatus
	for _, st := range m.instances {
		if st.AppID == appID && st.Env == env {
			out = append(out, st)
		}
	}
	return out, nil
}

type recAudit struct {
	mu     sync.Mutex
	events []AuditEvent
}

func (a *recAudit) Record(_ context.Context, e AuditEvent) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, e)
	return nil
}

func (a *recAudit) Query(_ context.Context, _ string, _ wake.Query) (wake.Page, error) {
	return wake.Page{}, nil
}

type recPub struct {
	mu       sync.Mutex
	releases []event.ReleasePublishedData
	killed   []event.FlagKilledData
}

func (p *recPub) PublishRelease(_ context.Context, d event.ReleasePublishedData) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.releases = append(p.releases, d)
	return nil
}

func (p *recPub) PublishFlagKilled(_ context.Context, d event.FlagKilledData) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.killed = append(p.killed, d)
	return nil
}

func TestFlagsWorkflowAndLongPoll(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	audit := &recAudit{}
	pub := &recPub{}
	svc := New(store, audit, pub, nil)

	docV1 := `{"flags":{"new-editor":{"default":"off","rules":[{"id":"staff","roles":["staff"],"serve":"on"}]}}}`
	if _, err := svc.PutDraft(ctx, "app1", "prod", docV1, 0, 0, Actor{Kind: "user", ID: "ada"}); err != nil {
		t.Fatalf("PutDraft: %v", err)
	}
	baseVer, diff, err := svc.DiffDraft(ctx, "app1", "prod")
	if err != nil || baseVer != 0 || len(diff) != 1 {
		t.Fatalf("DiffDraft = (%d, %v, %v)", baseVer, diff, err)
	}

	rel1, err := svc.PublishRelease(ctx, "app1", "prod", Publication{Comment: "initial", DraftRevision: 1}, Actor{Kind: "user", ID: "ada"})
	if err != nil || rel1.Version != 1 {
		t.Fatalf("PublishRelease v1 = (%+v, %v)", rel1, err)
	}

	// Evaluate for staff user -> on.
	ev, err := svc.Evaluate(ctx, "app1", "prod", "new-editor", vane.Context{Subject: "u1", Roles: []string{"staff"}}, false)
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
		polled, changed, pollErr = svc.PollRelease(ctx, "app1", "prod", 1, 5*time.Second)
	}()
	time.Sleep(30 * time.Millisecond)

	rel2, err := svc.KillFlag(ctx, "app1", "prod", "new-editor", true, "bug", Actor{Kind: "user", ID: "ada"})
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

	// Rollback to v1 -> v3.
	rel3, err := svc.RollbackRelease(ctx, "app1", "prod", 1, "restore", Actor{Kind: "user", ID: "ada"})
	if err != nil || rel3.Version != 3 {
		t.Fatalf("RollbackRelease = (%+v, %v)", rel3, err)
	}
	snap3, err := svc.Snapshot(ctx, "app1", "prod", vane.Context{Subject: "u1", Roles: []string{"staff"}})
	if err != nil || len(snap3.Flags) != 1 {
		t.Fatalf("Snapshot after rollback = (%+v, %v)", snap3, err)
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
	store := newMemStore()
	svc := New(store, nil, nil, nil)
	publish := func(p Publication) error {
		_, err := svc.PublishRelease(ctx, "shop", "prod", p, Actor{})
		return err
	}
	save := func(doc string, base, revision int64) (domain.Draft, error) {
		return svc.PutDraft(ctx, "shop", "prod", doc, base, revision, Actor{})
	}
	if err := publish(Publication{DocumentJSON: live}); err != nil {
		t.Fatal(err)
	}
	draft, err := save(edited, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.KillFlag(ctx, "shop", "prod", "pay", true, "", Actor{}); err != nil {
		t.Fatal(err)
	}

	for name, p := range map[string]Publication{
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
	if _, err := svc.DiscardDraft(ctx, "shop", "prod", draft.Revision+1, Actor{}); !conflict(err) {
		t.Errorf("discarding another draft = %v, want a conflict", err)
	}
	if rel, _ := svc.GetRelease(ctx, "shop", "prod", 0); rel.Version != 2 || !rel.Document.Flags["pay"].Killed {
		t.Fatalf("live = %+v, want v2 with pay killed", rel)
	}

	// A document of its own leaves the draft alone.
	if err := publish(Publication{DocumentJSON: killed, BaseVersion: 2}); err != nil {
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
	if err := publish(Publication{BaseVersion: 3, DraftRevision: draft.Revision}); err != nil {
		t.Fatal(err)
	}
	if d, _ := svc.GetDraft(ctx, "shop", "prod"); d.Revision != 0 {
		t.Errorf("draft = %+v, want none", d)
	}
}

type countingStore struct {
	*memStore
	documents int
}

func (s *countingStore) LatestRelease(ctx context.Context, app, env string) (domain.Release, bool, error) {
	s.documents++
	return s.memStore.LatestRelease(ctx, app, env)
}

func (s *countingStore) GetRelease(ctx context.Context, app, env string, v int64) (domain.Release, bool, error) {
	s.documents++
	return s.memStore.GetRelease(ctx, app, env, v)
}

// A release is read and compiled once, and the next one takes its place at
// once. Waiting for one reads no document at all.
func TestReleasesAreReadOnce(t *testing.T) {
	ctx := t.Context()
	store := &countingStore{memStore: newMemStore()}
	svc := New(store, nil, nil, nil)
	on := func() bool {
		t.Helper()
		snap, err := svc.Snapshot(ctx, "shop", "prod", vane.Context{Subject: "u1"})
		if err != nil {
			t.Fatal(err)
		}
		ev, err := svc.Evaluate(ctx, "shop", "prod", "pay", vane.Context{Subject: "u1"}, false)
		if err != nil || ev.ReleaseVersion != snap.ReleaseVersion {
			t.Fatalf("Evaluate = %+v, %v, want release %d", ev, err, snap.ReleaseVersion)
		}
		return snap.Flags["pay"].Value == true && ev.Evaluation.Value == true
	}
	if on() {
		t.Error("pay is on before the first release")
	}
	if _, err := svc.PublishRelease(ctx, "shop", "prod", Publication{DocumentJSON: `{"flags":{"pay":{"default":"on"}}}`}, Actor{}); err != nil {
		t.Fatal(err)
	}
	store.documents = 0
	for range 10 {
		if !on() {
			t.Fatal("pay is off")
		}
		if _, changed, err := svc.PollRelease(ctx, "shop", "prod", 1, time.Nanosecond); changed || err != nil {
			t.Fatalf("PollRelease = %v, %v", changed, err)
		}
	}
	if store.documents != 1 {
		t.Errorf("the document was read %d times, want once", store.documents)
	}
	if _, err := svc.KillFlag(ctx, "shop", "prod", "pay", true, "", Actor{}); err != nil {
		t.Fatal(err)
	}
	if on() {
		t.Error("pay is on once killed")
	}
	if rel, changed, err := svc.PollRelease(ctx, "shop", "prod", 1, time.Nanosecond); !changed || err != nil || rel.Version != 2 || !rel.Document.Flags["pay"].Killed {
		t.Errorf("PollRelease = %+v, %v, %v", rel, changed, err)
	}
}
