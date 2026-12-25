package outbound

import (
	"net/http"
	"net/netip"
	"strings"

	"github.com/luminyra/hail"
	"github.com/luminyra/trans/client"
)

// Networks says where webhooks may be posted to: anywhere but to internal
// networks, unless they are listed.
type Networks struct {
	allow []netip.Prefix
	guard *client.Guard
}

// NewNetworks returns Networks that let webhooks reach allow too.
func NewNetworks(allow []netip.Prefix) (*Networks, error) {
	guard, err := client.NewGuard(client.GuardConfig{Allow: allow, MaxRedirects: -1})
	if err != nil {
		return nil, err
	}
	return &Networks{allow: allow, guard: guard}, nil
}

// Client returns what posts webhooks. It looks at the address that it connects
// to, whatever name stood for it, and follows no redirect.
func (n *Networks) Client() *http.Client {
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.MaxIdleConnsPerHost = hail.DefaultInFlight
	return n.guard.Client(base)
}

// Reachable reports whether host may be posted to, as far as it tells: what a
// name stands for is looked at when mast connects. listed says that it is an
// address in a network that was allowed.
func (n *Networks) Reachable(host string) (ok, listed bool) {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		host = "127.0.0.1"
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return !oddAddress(host), false
	}
	for _, p := range n.allow {
		listed = listed || p.Contains(ip.Unmap())
	}
	return n.guard.CheckAddr(netip.AddrPortFrom(ip, 443)) == nil, listed
}

// oddAddress reports a host that is an IP address in a form that some programs
// read and others do not, such as 127.1, 0x7f000001 or 2130706433: what ends in
// a number is no name.
func oddAddress(host string) bool {
	last := host[strings.LastIndexByte(host, '.')+1:]
	hex, isHex := strings.CutPrefix(last, "0x")
	return strings.Trim(last, "0123456789") == "" || isHex && strings.Trim(hex, "0123456789abcdef") == ""
}
