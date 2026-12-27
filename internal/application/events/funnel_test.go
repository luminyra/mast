package events_test

import (
	"strings"
	"testing"
	"time"

	"github.com/luminyra/mast/internal/application/events"
)

func TestFunnelValidation(t *testing.T) {
	q := events.Funnel{
		Env: "prod", Source: "backend", Steps: []string{"view", "view", "buy"},
		StartTime: time.Unix(0, 0), EndTime: time.Unix(93*24*3600, 0),
	}
	if err := q.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*events.Funnel){
		"no source":           func(q *events.Funnel) { q.Source = "" },
		"all environments":    func(q *events.Funnel) { q.Env = "" },
		"empty":               func(q *events.Funnel) { q.EndTime = q.StartTime },
		"too long":            func(q *events.Funnel) { q.EndTime = q.EndTime.Add(time.Second) },
		"no steps":            func(q *events.Funnel) { q.Steps = nil },
		"too many steps":      func(q *events.Funnel) { q.Steps = make([]string, 13) },
		"empty step":          func(q *events.Funnel) { q.Steps = []string{"view", ""} },
		"nul":                 func(q *events.Funnel) { q.Link = "a\x00b" },
		"long name":           func(q *events.Funnel) { q.Channel = strings.Repeat("x", 129) },
		"invalid referral":    func(q *events.Funnel) { q.Referral = "1" },
		"unknown attribution": func(q *events.Funnel) { q.Attribution = "every" },
	} {
		bad := q
		change(&bad)
		if bad.Validate() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
