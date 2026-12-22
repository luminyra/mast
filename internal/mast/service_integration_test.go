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
