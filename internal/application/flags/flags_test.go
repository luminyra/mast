package flags

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/mast/api/event"
	domain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/vane"
	"github.com/luminyra/wake"
)

type memStore struct {
	mu        sync.Mutex
	drafts    map[string]domain.Draft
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

func (m *memStore) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func (m *memStore) GetDraft(_ context.Context, appID, env string) (domain.Draft, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.drafts[appID+":"+env]
	return d, ok, nil
}

func (m *memStore) SaveDraft(_ context.Context, d domain.Draft) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.drafts[d.AppID+":"+d.Env] = d
	return nil
}

func (m *memStore) DeleteDraft(_ context.Context, appID, env string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := appID + ":" + env
	_, ok := m.drafts[k]
	delete(m.drafts, k)
	return ok, nil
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

func (m *memStore) ListReleases(_ context.Context, appID, env string, limit int) ([]domain.Release, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.releases[appID+":"+env]
	out := make([]domain.Release, 0, min(len(list), limit))
	for i := len(list) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, list[i])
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

func (m *memStore) ListInstances(_ context.Context, appID, env string) ([]domain.InstanceStatus, error) {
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
	if _, err := svc.PutDraft(ctx, "app1", "prod", docV1, 0, Actor{Kind: "user", ID: "ada"}); err != nil {
		t.Fatalf("PutDraft: %v", err)
	}
	baseVer, diff, err := svc.DiffDraft(ctx, "app1", "prod")
	if err != nil || baseVer != 0 || len(diff) != 1 {
		t.Fatalf("DiffDraft = (%d, %v, %v)", baseVer, diff, err)
	}

	rel1, err := svc.PublishRelease(ctx, "app1", "prod", "initial", "", Actor{Kind: "user", ID: "ada"})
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
