package events

import (
	"slices"
	"strings"
	"testing"
)

func TestWords(t *testing.T) {
	for name, want := range map[string]string{
		"access_token-raw": "access token raw", "accessTokenV2": "access token v 2", "HTTPToken": "http token",
		"TOKEN_VALUE": "token value", "__a..b c/d": "a b c d", "ID": "id", "令牌Token值": "令牌 token值", "": "",
	} {
		if got := strings.Join(words(name), " "); got != want {
			t.Errorf("words(%q) = %q, want %q", name, got, want)
		}
	}
}

// FuzzNames checks that a name with "token" in it is only shown for a reason:
// it counts tokens, names a kind of them, or both.
func FuzzNames(f *testing.F) {
	for _, s := range []string{"access_token_raw", "maxTokens", "tokenSSN", "tokentype", "tokens", "to_ken"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		m := meaningOf(name)
		lower := strings.ToLower(name)
		if m != open || !strings.Contains(lower, "token") {
			return
		}
		if !slices.ContainsFunc(tokenKinds, func(kind string) bool { return strings.Contains(lower, kind) }) {
			t.Errorf("%q is shown", name)
		}
	})
}
