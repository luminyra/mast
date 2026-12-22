package events

import (
	"testing"
	"time"
)

func TestSchemaValidation(t *testing.T) {
	s := Schema{
		AppID:  "app1",
		Name:   "checkout.completed",
		Strict: true,
		Fields: []Field{
			{Name: "plan", Type: FieldString, Required: true, EnumValues: []string{"free", "pro"}},
			{Name: "amount", Type: FieldNumber, Required: true},
			{Name: "trial", Type: FieldBool},
		},
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("schema.Validate: %v", err)
	}
	if err := s.ValidateProperties(map[string]any{"plan": "pro", "amount": 19.99, "trial": false}); err != nil {
		t.Fatalf("valid props rejected: %v", err)
	}
	if err := s.ValidateProperties(map[string]any{"plan": "enterprise", "amount": 10.0}); err == nil {
		t.Fatalf("expected enum error")
	}
	if err := s.ValidateProperties(map[string]any{"plan": "pro", "amount": 10.0, "extra": "nope"}); err == nil {
		t.Fatalf("expected strict extra field error")
	}
	if err := s.ValidateProperties(map[string]any{"plan": "pro"}); err == nil {
		t.Fatalf("expected missing required field error")
	}
}

func TestRedactProperties(t *testing.T) {
	in := map[string]any{
		"plan":     "pro",
		"password": "hunter2",
		"nested": map[string]any{
			"api_key": "secret",
			"note":    "Authorization: Bearer abcdefgh12345678 and sk_live1234567890abcd",
		},
	}
	out := RedactProperties(in)
	if out["password"] != RedactedValue {
		t.Fatalf("password not redacted: %v", out["password"])
	}
	nested := out["nested"].(map[string]any)
	if nested["api_key"] != RedactedValue {
		t.Fatalf("nested api_key not redacted: %v", nested["api_key"])
	}
	note := nested["note"].(string)
	if note != "Authorization: Bearer [REDACTED] and [REDACTED]" {
		t.Fatalf("unexpected redacted note: %q", note)
	}
}

func TestNormalizeTimestamp(t *testing.T) {
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	// Client clock is 10 minutes fast: sentAt = now + 10m, occurredAt = now + 9m -> adjusted to now - 1m.
	got := NormalizeTimestamp(now.Add(9*time.Minute), now.Add(10*time.Minute), now)
	want := now.Add(-1 * time.Minute)
	if !got.Equal(want) {
		t.Fatalf("NormalizeTimestamp = %v, want %v", got, want)
	}
	// Far future without sentAt gets clamped to receivedAt.
	gotFuture := NormalizeTimestamp(now.Add(2*time.Hour), time.Time{}, now)
	if !gotFuture.Equal(now) {
		t.Fatalf("future timestamp not clamped: %v", gotFuture)
	}
}
