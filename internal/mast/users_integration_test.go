//go:build integration

package mast

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/seal"
)

// Ward is asked for its keys once: when it goes away right after an app was
// added, whoever has a token goes on. Only the users of an app that is off, that
// has only events taken, or that is gone are refused.
func TestUsersWithoutWard(t *testing.T) {
	t.Parallel()
	key, err := seal.GenerateKey("EdDSA")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /.well-known/jwks.json", ring.Handler(time.Minute))
	mux.HandleFunc("GET /oauth2/apps", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"apps":[{"app_id":%q}]}`, r.URL.Query().Get("app_id"))
	})
	ward := httptest.NewServer(mux)
	defer ward.Close()
	signer, err := seal.NewSigner(seal.SignerConfig{Issuer: ward.URL, Keys: ring, Type: seal.AccessTokenType})
	if err != nil {
		t.Fatal(err)
	}
	r, err := start(t, casktest.URL(t, "MAST_TEST_DATABASE_URL"), 34, shop, operators+"[auth]\nissuer = \""+ward.URL+"\"\nconsole_app = \"console\"\n")
	if err != nil {
		t.Fatal(err)
	}
	const release = `{"documentJson":"{\"flags\":{\"pay\":{\"default\":\"on\"}}}"}`
	done(t, r, "POST", "/v1/apps/shop/envs/prod/releases", release, "")
	token := func(app string) string {
		s, err := signer.Sign(t.Context(), seal.Token{Subject: "u1", Audience: []string{app}, TTL: time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	// expect has a user of an app ask for the flags of one, and the browser of the
	// same user ask the edge for them.
	expect := func(of, app string, code int, reason string, edge int) {
		t.Helper()
		if got, answer := call(t, r, "POST", "/v1/apps/"+app+"/envs/prod:snapshot", token(of), "{}"); got != code || !strings.Contains(answer, reason) {
			t.Errorf("a user of %s at %s: %d %s, want %d %s", of, app, got, answer, code, reason)
		}
		if got, answer := call(t, r, "GET", "/v1/edge/apps/"+app+"/envs/prod/snapshot", token(of), ""); got != edge {
			t.Errorf("the browser of a user of %s at %s: %d %s, want %d", of, app, got, answer, edge)
		}
	}
	expect("shop", "shop", http.StatusOK, "", http.StatusOK)
	expect("blog", "shop", http.StatusUnauthorized, "", http.StatusUnauthorized)
	for _, app := range []string{"blog", "gone"} {
		done(t, r, "POST", "/v1/admin/apps", `{"appId":"`+app+`"}`, "")
	}
	done(t, r, "POST", "/v1/admin/apps", `{"appId":"feed","eventsOnly":true}`, "")
	done(t, r, "POST", "/v1/apps/blog/envs/prod/releases", release, "")

	ward.Close()
	expect("shop", "shop", http.StatusOK, "", http.StatusOK)
	expect("blog", "blog", http.StatusOK, "", http.StatusOK)
	expect("console", "shop", http.StatusForbidden, "MAST_FORBIDDEN", http.StatusOK)
	expect("feed", "feed", http.StatusForbidden, "MAST_EVENTS_ONLY", http.StatusForbidden)
	done(t, r, "POST", "/v1/admin/apps/blog:disable", `{}`, "")
	expect("blog", "blog", http.StatusForbidden, "MAST_APP_DISABLED", http.StatusForbidden)
	expect("shop", "shop", http.StatusOK, "", http.StatusOK)

	// One of an app that was deleted is nobody to another app's.
	expect("gone", "shop", http.StatusForbidden, "MAST_FORBIDDEN", http.StatusOK)
	done(t, r, "DELETE", "/v1/admin/apps/gone", "", "")
	expect("gone", "shop", http.StatusForbidden, "MAST_FORBIDDEN", http.StatusOK)
	expect("gone", "gone", http.StatusForbidden, "MAST_FORBIDDEN", http.StatusNotFound)
	if !strings.Contains(r.log.String(), `"level":"INFO","msg":"refused a user of an app that is not served","app":"gone"`) {
		t.Error("the log does not tell of it")
	}
}
