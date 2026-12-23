//go:build integration

package mast

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/cask/casktest"
	mastv1 "github.com/luminyra/mast/api/gen/go/mast/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

// replica is a mast that runs in the test.
type replica struct {
	addrs map[string]net.Addr
	stop  context.CancelFunc
	done  chan error
}

// start runs a mast on the database at url with settings, TOML that comes
// after the top-level ones, and waits until it serves or ends.
func start(t *testing.T, url string, node int, settings string) (*replica, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mast.toml")
	config := fmt.Sprintf(`node_id = %d
[database]
url = %q
[http]
addr = "127.0.0.1:0"
[grpc]
addr = "127.0.0.1:0"
[internal]
addr = "127.0.0.1:0"
`, node, url) + settings
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	r := &replica{stop: cancel, done: make(chan error, 1)}
	started := make(chan map[string]net.Addr, 1)
	go func() {
		r.done <- Run(ctx, []string{"-config", path}, Options{
			Version: "test", Log: io.Discard,
			Lookup:  func(string) (string, bool) { return "", false },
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

// Two replicas with the same node_id would make the same IDs, so the second
// does not start, and says why.
func TestNodeIDIsOneReplicas(t *testing.T) {
	t.Parallel()
	url := casktest.URL(t, "MAST_TEST_DATABASE_URL")
	const apps = "[[apps]]\nid = \"shop\"\nkeys = [\"mk_test\"]\n"
	if _, err := start(t, url, 7, apps); err != nil {
		t.Fatal(err)
	}
	if _, err := start(t, url, 7, apps); err == nil || !strings.Contains(err.Error(), "node_id 7") {
		t.Errorf("a second replica with node_id 7 = %v, want it refused", err)
	}
	if _, err := start(t, url, 8, apps); err != nil {
		t.Errorf("a replica with node_id 8 = %v", err)
	}
}

// Backends poll for releases all the time, and a poll waits for one. It must
// not hold up a mast that stops.
func TestStopsWhileABackendPolls(t *testing.T) {
	t.Parallel()
	r, err := start(t, casktest.URL(t, "MAST_TEST_DATABASE_URL"), 9, "[[apps]]\nid = \"shop\"\nkeys = [\"mk_test\"]\n")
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
