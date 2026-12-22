// Package testkit provides an in-memory end-to-end test server for mast
// covering gRPC, HTTP/JSON, edge endpoints (/v1/edge/...), and platform event decoding.
package testkit

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"time"

	mastv1 "github.com/luminyra/mast/api/gen/go/mast/v1"
	"github.com/luminyra/mast/internal/adapter/audit"
	appevents "github.com/luminyra/mast/internal/application/events"
	appexp "github.com/luminyra/mast/internal/application/experiments"
	appflags "github.com/luminyra/mast/internal/application/flags"
	evdomain "github.com/luminyra/mast/internal/domain/events"
	expdomain "github.com/luminyra/mast/internal/domain/experiments"
	flagdomain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/mast/internal/port/edge"
	"github.com/luminyra/mast/internal/port/rpc"
	"github.com/luminyra/wake"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

// Harness runs mast's real RPC and Edge servers in-process on memory stores.
type Harness struct {
	GRPCAddr string
	EdgeURL  string
	OpKey    string
	AppKey   string
	Flags    *appflags.Service
	Events   *appevents.Service
	Exps     *appexp.Service

	grpcSrv *grpc.Server
	edgeSrv *httptest.Server
}

// Start launches an isolated in-memory mast harness for tests.
func Start() (*Harness, error) {
	const (
		appID  = "demo"
		opKey  = "mo_test_operator_key"
		appKey = "mk_test_demo_key"
	)
	wakeRec, err := wake.New(wake.NewMemory(), wake.Options{Chain: true})
	if err != nil {
		return nil, err
	}
	aud := audit.Wake{R: wakeRec}

	fStore := newMemFlagStore()
	eStore := newMemEventStore()
	xStore := newMemExpStore()

	fSvc := appflags.New(fStore, aud, nil, appflags.NewHub())
	eSvc := appevents.New(eStore, nil, nil, nil, nil, aud)
	xSvc := appexp.New(xStore, eStore, aud, nil, nil)

	auth := rpc.NewAuth([]string{appID}, map[string][]string{appID: {appKey}}, map[string]string{"ops": opKey}, nil, false)
	_ = slog.Default()

	var lc net.ListenConfig
	lis, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	gs := grpc.NewServer(grpc.UnaryInterceptor(func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		md, _ := metadata.FromIncomingContext(ctx)
		authHeader := ""
		if vals := md.Get("authorization"); len(vals) > 0 {
			authHeader = vals[0]
		}
		ctx, err := auth.Authenticate(ctx, authHeader)
		if err != nil {
			return nil, err
		}
		return handler(ctx, req)
	}))
	mastv1.RegisterFlagServiceServer(gs, &rpc.Flags{Service: fSvc, Auth: auth})
	mastv1.RegisterEventServiceServer(gs, &rpc.Events{Service: eSvc, Auth: auth})
	mastv1.RegisterExperimentServiceServer(gs, &rpc.Experiments{Service: xSvc, Auth: auth})
	go func() { _ = gs.Serve(lis) }()

	edgeHandler := &edge.Handler{Flags: fSvc, AllowedApps: []string{appID}, AllowedOrigins: []string{"*"}}
	edgeIngester := &edge.Ingester{Events: eSvc, Base: edgeHandler}
	mux := http.NewServeMux()
	edgeHandler.Register(mux, edgeIngester)
	es := httptest.NewServer(mux)

	return &Harness{
		GRPCAddr: lis.Addr().String(),
		EdgeURL:  es.URL,
		OpKey:    opKey,
		AppKey:   appKey,
		Flags:    fSvc,
		Events:   eSvc,
		Exps:     xSvc,
		grpcSrv:  gs,
		edgeSrv:  es,
	}, nil
}

// Close shuts down the test servers.
func (h *Harness) Close() {
	h.grpcSrv.Stop()
	h.edgeSrv.Close()
}

// DialGRPC opens an insecure gRPC connection authenticated with key.
func (h *Harness) DialGRPC(key string) (*grpc.ClientConn, error) {
	return grpc.NewClient(h.GRPCAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithUnaryInterceptor(func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
			ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+key)
			return invoker(ctx, method, req, reply, cc, opts...)
		}),
	)
}

// --- In-memory stores for fast end-to-end tests ---

type memFlagStore struct {
	mu        sync.Mutex
	drafts    map[string]flagdomain.Draft
	revision  int64
	releases  map[string][]flagdomain.Release
	instances map[string]flagdomain.InstanceStatus
}

func newMemFlagStore() *memFlagStore {
	return &memFlagStore{
		drafts:    map[string]flagdomain.Draft{},
		releases:  map[string][]flagdomain.Release{},
		instances: map[string]flagdomain.InstanceStatus{},
	}
}

func (m *memFlagStore) Tx(ctx context.Context, _, _ string, fn func(context.Context) error) error {
	return fn(ctx)
}
func (m *memFlagStore) GetDraft(_ context.Context, app, env string) (flagdomain.Draft, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.drafts[app+":"+env]
	return d, ok, nil
}
func (m *memFlagStore) SaveDraft(_ context.Context, d flagdomain.Draft) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.revision++
	d.Revision = m.revision
	m.drafts[d.AppID+":"+d.Env] = d
	return d.Revision, nil
}
func (m *memFlagStore) DeleteDraft(_ context.Context, app, env string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.drafts[app+":"+env]
	delete(m.drafts, app+":"+env)
	return ok, nil
}
func (m *memFlagStore) LatestVersion(ctx context.Context, app, env string) (int64, error) {
	r, _, err := m.LatestRelease(ctx, app, env)
	return r.Version, err
}
func (m *memFlagStore) LatestRelease(_ context.Context, app, env string) (flagdomain.Release, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.releases[app+":"+env]
	if len(l) == 0 {
		return flagdomain.Release{}, false, nil
	}
	return l[len(l)-1], true, nil
}
func (m *memFlagStore) GetRelease(_ context.Context, app, env string, v int64) (flagdomain.Release, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.releases[app+":"+env] {
		if r.Version == v {
			return r, true, nil
		}
	}
	return flagdomain.Release{}, false, nil
}
func (m *memFlagStore) ListReleases(_ context.Context, app, env string, before int64, limit int) ([]flagdomain.Release, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.releases[app+":"+env]
	out := make([]flagdomain.Release, 0, min(len(l), limit))
	for i := len(l) - 1; i >= 0 && len(out) < limit; i-- {
		if l[i].Version < before {
			out = append(out, l[i])
		}
	}
	return out, nil
}
func (m *memFlagStore) CreateRelease(_ context.Context, r flagdomain.Release) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.releases[r.AppID+":"+r.Env] = append(m.releases[r.AppID+":"+r.Env], r)
	return nil
}
func (m *memFlagStore) UpsertInstance(_ context.Context, st flagdomain.InstanceStatus) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.instances[st.AppID+":"+st.Env+":"+st.InstanceID] = st
	return nil
}
func (m *memFlagStore) ListInstances(_ context.Context, app, env string, since time.Time) ([]flagdomain.InstanceStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []flagdomain.InstanceStatus
	for _, st := range m.instances {
		if st.AppID == app && st.Env == env && !st.LastSeenAt.Before(since) {
			out = append(out, st)
		}
	}
	return out, nil
}
func (m *memFlagStore) DeleteInstances(context.Context, time.Time) error { return nil }

type memEventStore struct {
	mu      sync.Mutex
	schemas map[string]evdomain.Schema
	events  []evdomain.Event
	seen    map[string]struct{}
	errors  []evdomain.IngestError
	aliases map[string]string
}

func newMemEventStore() *memEventStore {
	return &memEventStore{
		schemas: map[string]evdomain.Schema{},
		seen:    map[string]struct{}{},
		aliases: map[string]string{},
	}
}

func (m *memEventStore) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }
func (m *memEventStore) UpsertSchema(_ context.Context, s evdomain.Schema) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.schemas[s.AppID+":"+s.Name] = s
	return nil
}
func (m *memEventStore) GetSchema(_ context.Context, app, name string) (evdomain.Schema, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.schemas[app+":"+name]
	return s, ok, nil
}
func (m *memEventStore) ListSchemas(_ context.Context, app string) ([]evdomain.Schema, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []evdomain.Schema
	for _, s := range m.schemas {
		if s.AppID == app {
			out = append(out, s)
		}
	}
	return out, nil
}
func (m *memEventStore) DeleteSchema(_ context.Context, app, name string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.schemas[app+":"+name]
	delete(m.schemas, app+":"+name)
	return ok, nil
}
func (m *memEventStore) InsertEvents(_ context.Context, batch []evdomain.Event) ([]evdomain.Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var inserted []evdomain.Event
	for _, ev := range batch {
		k := ev.AppID + ":" + ev.EventID
		if _, exists := m.seen[k]; exists {
			continue
		}
		m.seen[k] = struct{}{}
		m.events = append(m.events, ev)
		inserted = append(inserted, ev)
	}
	return inserted, nil
}

func (m *memEventStore) RecordIngestErrors(_ context.Context, errs []evdomain.IngestError) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.errors = append(m.errors, errs...)
	return nil
}
func (m *memEventStore) UpsertAlias(_ context.Context, a evdomain.Alias) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.aliases[a.AppID+":"+a.AnonymousID] = a.SubjectID
	return nil
}
func (m *memEventStore) ResolveAliases(_ context.Context, appID string, anonymousIDs []string) (map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]string{}
	for _, id := range anonymousIDs {
		if s, ok := m.aliases[appID+":"+id]; ok {
			out[id] = s
		}
	}
	return out, nil
}

func (m *memEventStore) ListRecentEvents(_ context.Context, app, env, name, subj string, _ appevents.Position, limit int) ([]evdomain.Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []evdomain.Event
	for i := len(m.events) - 1; i >= 0 && len(out) < limit; i-- {
		e := m.events[i]
		if e.AppID != app {
			continue
		}
		if env != "" && e.Env != env {
			continue
		}
		if name != "" && e.Name != name {
			continue
		}
		if subj != "" && e.SubjectID != subj && e.AnonymousID != subj {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}
func (m *memEventStore) ListIngestErrors(_ context.Context, app string, _ appevents.Position, limit int) ([]evdomain.IngestError, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []evdomain.IngestError
	for i := len(m.errors) - 1; i >= 0 && len(out) < limit; i-- {
		if m.errors[i].AppID == app {
			out = append(out, m.errors[i])
		}
	}
	return out, nil
}
func (m *memEventStore) DeleteIngestErrors(context.Context, time.Time) error { return nil }
func (m *memEventStore) RollUp(context.Context, evdomain.Granularity, time.Time) (int, error) {
	return 0, nil
}
func (m *memEventStore) QueryMetricSeries(_ context.Context, _, _, _ string, _ evdomain.Granularity, _, _ time.Time) ([]evdomain.MetricPoint, error) {
	return nil, nil
}
func (m *memEventStore) StartArchive(_ context.Context, _ time.Time) error { return nil }
func (m *memEventStore) ListArchiveBatch(_ context.Context, _ time.Time, _ evdomain.Event, _ int) ([]evdomain.Event, error) {
	return nil, nil
}
func (m *memEventStore) DeleteArchivedEvents(_ context.Context, _ string, _ []string) error {
	return nil
}

func (m *memEventStore) ListExposures(_ context.Context, app, env, flagKey string, start, end time.Time) ([]expdomain.Exposure, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []expdomain.Exposure
	for _, e := range m.events {
		if e.AppID != app || e.Env != env || e.Name != evdomain.ExposureEventName {
			continue
		}
		if f, _ := e.Properties["flag"].(string); f != flagKey {
			continue
		}
		if !start.IsZero() && e.OccurredAt.Before(start) {
			continue
		}
		if !end.IsZero() && e.OccurredAt.After(end) {
			continue
		}
		subj := e.SubjectID
		if subj == "" {
			if mapped, ok := m.aliases[app+":"+e.AnonymousID]; ok {
				subj = mapped
			} else {
				subj = e.AnonymousID
			}
		}
		variant, _ := e.Properties["variant"].(string)
		out = append(out, expdomain.Exposure{SubjectID: subj, Variant: variant, ExposedAt: e.OccurredAt})
	}
	return out, nil
}

func (m *memEventStore) ListOutcomes(_ context.Context, app, env string, eventNames []string, start, end time.Time) ([]expdomain.OutcomeEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	wanted := map[string]struct{}{}
	for _, n := range eventNames {
		wanted[n] = struct{}{}
	}
	var out []expdomain.OutcomeEvent
	for _, e := range m.events {
		if e.AppID != app || e.Env != env {
			continue
		}
		if _, ok := wanted[e.Name]; !ok {
			continue
		}
		if !start.IsZero() && e.OccurredAt.Before(start) {
			continue
		}
		if !end.IsZero() && e.OccurredAt.After(end) {
			continue
		}
		subj := e.SubjectID
		if subj == "" {
			if mapped, ok := m.aliases[app+":"+e.AnonymousID]; ok {
				subj = mapped
			} else {
				subj = e.AnonymousID
			}
		}
		var v float64
		hasVal := false
		if e.Value != nil {
			v = *e.Value
			hasVal = true
		}
		out = append(out, expdomain.OutcomeEvent{SubjectID: subj, EventName: e.Name, Value: v, HasValue: hasVal, OccurredAt: e.OccurredAt})
	}
	return out, nil
}

type memExpStore struct {
	mu      sync.Mutex
	exps    map[string]expdomain.Experiment
	results map[string]expdomain.Results
}

func newMemExpStore() *memExpStore {
	return &memExpStore{exps: map[string]expdomain.Experiment{}, results: map[string]expdomain.Results{}}
}

func (m *memExpStore) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }
func (m *memExpStore) CreateExperiment(_ context.Context, exp expdomain.Experiment) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.exps[exp.AppID+":"+exp.Env+":"+exp.ID] = exp
	return nil
}
func (m *memExpStore) GetExperiment(_ context.Context, app, env, id string) (expdomain.Experiment, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.exps[app+":"+env+":"+id]
	return e, ok, nil
}
func (m *memExpStore) ListExperiments(_ context.Context, app, env string) ([]expdomain.Experiment, error) {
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
func (m *memExpStore) UpdateExperiment(_ context.Context, exp expdomain.Experiment) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.exps[exp.AppID+":"+exp.Env+":"+exp.ID] = exp
	return nil
}
func (m *memExpStore) SaveResults(_ context.Context, app, env string, res expdomain.Results) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.results[app+":"+env+":"+res.ExperimentID] = res
	return nil
}
func (m *memExpStore) GetResults(_ context.Context, app, env, id string) (expdomain.Results, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.results[app+":"+env+":"+id]
	return r, ok, nil
}

// MustJSON encodes v to compact JSON for test readability.
func MustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("MustJSON: %v", err))
	}
	return string(b)
}
