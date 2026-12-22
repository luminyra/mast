package event

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestSubjectsAndMatches(t *testing.T) {
	if got := Subject("", "app1", ReleasePublished); got != "mast.events.app1.flag.release.published" {
		t.Fatalf("Subject() = %q", got)
	}
	if got := Subject("custom", "app1", FlagKilled); got != "custom.app1.flag.killed" {
		t.Fatalf("Subject(custom) = %q", got)
	}
	if got := Subjects("", ""); got != "mast.events.>" {
		t.Fatalf("Subjects(empty) = %q", got)
	}
	if got := Subjects("", "app1"); got != "mast.events.app1.>" {
		t.Fatalf("Subjects(app1) = %q", got)
	}
	if !ReleasePublished.Matches("flag.*") || !ReleasePublished.Matches("*") || ReleasePublished.Matches("event.*") {
		t.Fatalf("unexpected Matches result")
	}
}

func TestEncodeDecode(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	in := Message[ReleasePublishedData]{
		Type:      ReleasePublished,
		AppID:     "app1",
		Timestamp: now,
		Data:      ReleasePublishedData{AppID: "app1", Env: "prod", Version: 3, SHA256: "abc"},
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	typ, err := TypeOf(raw)
	if err != nil || typ != ReleasePublished {
		t.Fatalf("TypeOf = %q, %v", typ, err)
	}
	out, err := Decode[ReleasePublishedData]("ev-1", raw)
	if err != nil {
		t.Fatal(err)
	}
	if out.ID != "ev-1" || out.Data.Version != 3 || !out.Timestamp.Equal(now) {
		t.Fatalf("unexpected decoded message: %+v", out)
	}
}

func TestMalformed(t *testing.T) {
	for _, body := range []string{`oops`, `{}`, `{"type":""}`, `{"type":7}`} {
		if _, err := TypeOf([]byte(body)); !errors.Is(err, ErrMalformed) {
			t.Errorf("TypeOf(%s) = %v, want ErrMalformed", body, err)
		}
	}
	if _, err := Decode[FlagKilledData]("1", []byte(`{"type":"flag.killed","data":{"version":"three"}}`)); !errors.Is(err, ErrMalformed) {
		t.Errorf("Decode = %v, want ErrMalformed", err)
	}
}
