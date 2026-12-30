package mast_test

import (
	"context"
	"errors"
	"testing"

	"github.com/luminyra/mast/event"
	mast "github.com/luminyra/mast/sdk/go"
)

// A receiver that names its app is told of that app's events alone.
func TestEventsOfOneApp(t *testing.T) {
	told := 0
	e := mast.Events{FlagKilled: func(context.Context, event.Message[event.FlagKilledData]) error { told++; return nil }}
	for _, c := range []struct {
		app, body string
		ok        bool
	}{
		{"shop", `{"type":"flag.killed","data":{"appId":"shop"}}`, true},
		{"", `{"type":"flag.killed","data":{"appId":"shop"}}`, true},
		{"blog", `{"type":"flag.killed","data":{"appId":"shop"}}`, false},
		{"shop", `{"type":"flag.killed","data":{}}`, false},
	} {
		told, e.AppID = 0, c.app
		err := e.Handle(t.Context(), "e1", []byte(c.body))
		if (err == nil) != c.ok || (told == 1) != c.ok || err != nil && !errors.Is(err, event.ErrMalformed) {
			t.Errorf("app %q, %s: told %d times, %v", c.app, c.body, told, err)
		}
	}
}
