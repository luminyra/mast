package mast_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/hail"
	"github.com/luminyra/mast/event"
	mast "github.com/luminyra/mast/sdk/go"
)

// An event goes to the function of its type. mast is told to send it again
// only when that could help.
func TestWebhook(t *testing.T) {
	const encoded = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"
	secret, err := hail.ParseSecret(encoded)
	if err != nil {
		t.Fatal(err)
	}
	var got []event.Message[event.FlagKilledData]
	var fail error
	h, err := mast.Webhook{
		Secrets: []string{encoded},
		Logger:  slog.New(slog.DiscardHandler),
		FlagKilled: func(_ context.Context, m event.Message[event.FlagKilledData]) error {
			got = append(got, m)
			return fail
		},
	}.Handler()
	if err != nil {
		t.Fatal(err)
	}
	post := func(body string, sign bool) int {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/hooks", strings.NewReader(body))
		if sign {
			now := time.Now()
			r.Header.Set(hail.HeaderID, "msg_1")
			r.Header.Set(hail.HeaderTimestamp, strconv.FormatInt(now.Unix(), 10))
			r.Header.Set(hail.HeaderSignature, hail.Sign("msg_1", now, []byte(body), secret))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	killed := `{"type":"flag.killed","timestamp":"2026-12-23T00:00:00Z","data":{"appId":"shop","flagKey":"pay","killed":true,"version":3}}`
	if code := post(killed, false); code != http.StatusUnauthorized || len(got) != 0 {
		t.Errorf("unsigned = %d after %d calls, want 401 and none", code, len(got))
	}
	if code := post(killed, true); code != http.StatusNoContent || len(got) != 1 || got[0].ID != "msg_1" || got[0].Data.AppID != "shop" || got[0].Data.FlagKey != "pay" {
		t.Errorf("signed = %d, %+v", code, got)
	}
	fail = errors.New("database is down")
	if code := post(killed, true); code != http.StatusInternalServerError {
		t.Errorf("a failure = %d, want 500", code)
	}
	for name, body := range map[string]string{
		"a type of the future":    `{"type":"flag.retired","data":{}}`,
		"a type nobody handles":   `{"type":"event.ingested","data":"not read"}`,
		"no type":                 `{"data":{}}`,
		"not JSON":                `oops`,
		"data of another version": `{"type":"flag.killed","data":{"version":"three"}}`,
	} {
		if code := post(body, true); code != http.StatusNoContent {
			t.Errorf("%s = %d, want 204", name, code)
		}
	}
	for _, secrets := range [][]string{nil, {"hunter2"}} {
		if _, err := (mast.Webhook{Secrets: secrets}).Handler(); err == nil {
			t.Errorf("Handler takes the secrets %q", secrets)
		}
	}
}
