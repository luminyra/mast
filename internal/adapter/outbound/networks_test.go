package outbound

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestReachable(t *testing.T) {
	n, err := NewNetworks([]netip.Prefix{netip.MustParsePrefix("10.1.2.0/24")})
	if err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string][2]bool{
		"hooks.example.com": {true, false}, "8.8.8.8": {true, false}, "10.1.2.3": {true, true}, "::ffff:10.1.2.3": {true, true},
		"10.1.3.3": {false, false}, "127.0.0.1": {false, false}, "localhost": {false, false}, "a.localhost.": {false, false}, "::1": {false, false},
		"169.254.169.254": {false, false}, "127.1": {false, false}, "0x7f000001": {false, false}, "2130706433": {false, false}, "0": {false, false},
	} {
		if ok, listed := n.Reachable(host); ok != want[0] || listed != want[1] {
			t.Errorf("%s = %v, %v, want %v", host, ok, listed, want)
		}
	}
}

// What a name stands for is looked at when mast connects.
func TestClientRefusesInternalAddresses(t *testing.T) {
	asked := false
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked = true }))
	defer s.Close()
	for _, allow := range [][]netip.Prefix{nil, {netip.MustParsePrefix("127.0.0.0/8")}} {
		n, err := NewNetworks(allow)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, s.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := n.Client().Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
		if (err == nil) != (allow != nil) || asked != (allow != nil) {
			t.Errorf("allowing %v: %v, asked %v", allow, err, asked)
		}
	}
}
