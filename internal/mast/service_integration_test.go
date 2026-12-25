//go:build integration

package mast

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/cask/casktest"
	mastv1 "github.com/luminyra/mast/api/gen/go/mast/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

const readKey1 = "mr_AbCdEfGhIjKlMnOpQrStUvWxYz-_0001"

// replica is a mast that runs in the test.
type replica struct {
	config string // its file
	log    *logBuffer
	addrs  map[string]net.Addr
	stop   context.CancelFunc
	done   chan error
}

// logBuffer is a log to read while it is written.
type logBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (l *logBuffer) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(b)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// shop is an app with a key, as a configuration had it before the apps were in
// the database.
const shop = "[[apps]]\nid = \"shop\"\nkeys = [\"mk_test\"]\n"

// importApps moves apps, which are written as shop is, into the database that
// the configuration at path names, as an upgrade does.
func importApps(t *testing.T, path, apps string) error {
	t.Helper()
	old := filepath.Join(t.TempDir(), "old.toml")
	if err := os.WriteFile(old, []byte(apps), 0o600); err != nil {
		t.Fatal(err)
	}
	return Import(t.Context(), []string{old, "-yes", "-config", path}, Options{Log: io.Discard, Lookup: func(string) (string, bool) { return "", false }}, io.Discard)
}

// start runs a mast on the database at url with settings, TOML that comes
// after the top-level ones, and env, and waits until it serves or ends. It
// imports apps first, unless they are empty.
func start(t *testing.T, url string, node int, apps, settings string, env ...string) (*replica, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mast.toml")
	r := &replica{config: path, log: &logBuffer{}, done: make(chan error, 1)}
	config := fmt.Sprintf(`node_id = %d
[secrets]
key = %q
[database]
url = %q
[http]
addr = "127.0.0.1:0"
[grpc]
addr = "127.0.0.1:0"
[internal]
addr = "127.0.0.1:0"
`, node, sealKey, url) + settings
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	if apps != "" {
		if err := importApps(t, path, apps); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	r.stop = cancel
	started := make(chan map[string]net.Addr, 1)
	go func() {
		r.done <- Run(ctx, []string{"-config", path}, Options{
			Version: "test", Log: r.log,
			Lookup: func(name string) (string, bool) {
				for _, e := range env {
					if value, ok := strings.CutPrefix(e, name+"="); ok {
						return value, true
					}
				}
				return "", false
			},
			Started: func(addrs map[string]net.Addr) { started <- addrs },
		})
	}()
	select {
	case r.addrs = <-started:
	case err := <-r.done:
		cancel()
		return nil, err
	case <-time.After(time.Minute):
		cancel()
		return nil, errors.New("mast did not start within a minute")
	}
	t.Cleanup(func() {
		cancel()
		if err := <-r.done; err != nil {
			t.Errorf("mast ended with %v", err)
		}
	})
	return r, nil
}

// post sends body to path of r's HTTP API with key.
func post(t *testing.T, r *replica, path, key, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+r.addrs["http"].String()+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(b)
}

// A read-only key from the configuration serves an app in its environment
// and changes nothing.
func TestReadOnlyKeyOverHTTP(t *testing.T) {
	t.Parallel()
	r, err := start(t, casktest.URL(t, "MAST_TEST_DATABASE_URL"), 11, shop+"read_keys.prod = [\""+readKey1+"\"]\n", "")
	if err != nil {
		t.Fatal(err)
	}
	const release = `{"documentJson":"{\"flags\":{\"pay\":{\"default\":\"on\"}}}"}`
	for _, tt := range []struct {
		key, path, body string
		status          int
		want            string
	}{
		{readKey1, "/envs/prod/releases", release, 403, "MAST_READ_ONLY_KEY"},
		{"mk_test", "/envs/prod/releases", release, 200, `"version":"1"`},
		{readKey1, "/envs/prod/flags/pay:kill", `{"killed":true}`, 403, "MAST_READ_ONLY_KEY"},
		{readKey1, "/envs/prod/releases:rollback", `{"targetVersion":1}`, 403, "MAST_READ_ONLY_KEY"},
		{readKey1, "/envs/prod:evaluate", `{"flagKey":"pay","caller":{"subject":"u"}}`, 200, `"valueJson":"true"`},
		{readKey1, "/envs/dev:evaluate", `{"flagKey":"pay","caller":{"subject":"u"}}`, 403, "MAST_KEY_ENVIRONMENT"},
		{readKey1, "/envs/prod/instances:report", `{"instanceId":"i1","appliedVersion":1}`, 200, `"i1"`},
		{readKey1, "/events:ingest", `{"events":[{"name":"viewed","subjectId":"u"}]}`, 200, `"accepted":1`},
		{"mr_wrong", "/envs/prod:evaluate", `{"flagKey":"pay"}`, 401, "MAST_UNAUTHENTICATED"},
		{"mk_test", "/envs/prod/flags/pay:kill", `{"killed":true}`, 200, `"version":"2"`},
	} {
		if status, answer := post(t, r, "/v1/apps/shop"+tt.path, tt.key, tt.body); status != tt.status || !strings.Contains(answer, tt.want) {
			t.Errorf("POST %s with %s = %d %s, want %d and %s", tt.path, tt.key, status, answer, tt.status, tt.want)
		}
	}
}

// Two replicas with the same node_id would make the same IDs, so the second
// does not start, and says why.
func TestNodeIDIsOneReplicas(t *testing.T) {
	t.Parallel()
	url := casktest.URL(t, "MAST_TEST_DATABASE_URL")
	if _, err := start(t, url, 7, shop, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := start(t, url, 7, "", ""); err == nil || !strings.Contains(err.Error(), "node_id 7") {
		t.Errorf("a second replica with node_id 7 = %v, want it refused", err)
	}
	if _, err := start(t, url, 8, "", ""); err != nil {
		t.Errorf("a replica with node_id 8 = %v", err)
	}
}

// Backends poll for releases all the time, and a poll waits for one. It must
// not hold up a mast that stops.
func TestStopsWhileABackendPolls(t *testing.T) {
	t.Parallel()
	r, err := start(t, casktest.URL(t, "MAST_TEST_DATABASE_URL"), 9, shop, "")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := grpc.NewClient(r.addrs["grpc"].String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	ctx, cancel := context.WithTimeout(metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer mk_test"), 50*time.Second)
	defer cancel()
	flags := mastv1.NewFlagServiceClient(conn)
	poll := func(seconds int32) (*mastv1.PollReleaseResponse, error) {
		return flags.PollRelease(ctx, &mastv1.PollReleaseRequest{AppId: "shop", Env: "prod", WaitSeconds: seconds})
	}
	if _, err := poll(1); err != nil { // connected and served
		t.Fatal(err)
	}
	polled := make(chan error, 1)
	go func() { _, err := poll(40); polled <- err }()
	time.Sleep(500 * time.Millisecond)
	begin := time.Now()
	r.stop()
	if err := <-polled; err != nil {
		t.Errorf("the poll ended with %v", err)
	}
	err = <-r.done
	r.done <- err // for the cleanup
	if took := time.Since(begin); err != nil || took > 5*time.Second {
		t.Errorf("mast ended with %v after %s", err, took)
	}
}

// A connection on which nothing comes holds up the HTTP server for 5 seconds,
// and the gRPC server takes calls meanwhile. Backends, which poll again at
// once after a poll that brought nothing, must not do that all the while.
func TestBackendsBackOffWhileMastStops(t *testing.T) {
	t.Parallel()
	r, err := start(t, casktest.URL(t, "MAST_TEST_DATABASE_URL"), 10, shop, "")
	if err != nil {
		t.Fatal(err)
	}
	var polls atomic.Int32
	ctx, cancel := context.WithCancel(metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer mk_test"))
	var backends, connected sync.WaitGroup
	defer backends.Wait()
	defer cancel()
	for range 10 {
		conn, err := grpc.NewClient(r.addrs["grpc"].String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err != nil {
			t.Fatal(err)
		}
		flags := mastv1.NewFlagServiceClient(conn)
		connected.Add(1)
		backends.Go(func() { // as the SDK does
			defer func() { _ = conn.Close() }()
			_, err := flags.PollRelease(ctx, &mastv1.PollReleaseRequest{AppId: "shop", Env: "prod", WaitSeconds: 1})
			if err != nil {
				t.Error(err)
			}
			connected.Done()
			for ctx.Err() == nil {
				polls.Add(1)
				if _, err := flags.PollRelease(ctx, &mastv1.PollReleaseRequest{AppId: "shop", Env: "prod", WaitSeconds: 25}); err != nil {
					select {
					case <-ctx.Done():
					case <-time.After(2 * time.Second):
					}
				}
			}
		})
	}
	idle, err := (&net.Dialer{}).DialContext(ctx, "tcp", r.addrs["http"].String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = idle.Close() }()
	connected.Wait()
	time.Sleep(500 * time.Millisecond)
	before, begin := polls.Load(), time.Now()
	r.stop()
	err = <-r.done
	r.done <- err // for the cleanup
	took, n := time.Since(begin), polls.Load()-before
	t.Logf("%d polls in the %s that mast took to stop", n, took)
	if err != nil || took < 2*time.Second || n > 50 {
		t.Errorf("mast ended with %v after %s and %d polls, want a slow stop with 5 polls of each backend at most", err, took, n)
	}
}
