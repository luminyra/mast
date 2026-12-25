package events

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestEraseTakesWholeIDs(t *testing.T) {
	at := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	x := NewEraser([]Erasure{NewErasure("shop", "user_0001", at), NewErasure("shop", "u1", at), NewErasure("shop", "12345678", at)}, nil)
	for name, tt := range map[string]struct{ in, want string }{
		"nothing of theirs":         {`{"a":"user_00011","b":"xuser_0001","c":"user_000"}`, ""},
		"text":                      {`{"a":"from user_0001, to user_0001.","b":"xuser_0001 user_0001"}`, `{"a":"from [DELETED USER], to [DELETED USER].","b":"xuser_0001 [DELETED USER]"}`},
		"a short ID":                {`{"size":"u1","owner_id":"u1","ownerId":"u1x","ids":["u1","u2"],"note":"u1 came"}`, `{"size":"u1","owner_id":"[DELETED USER]","ownerId":"u1x","ids":["[DELETED USER]","u2"],"note":"u1 came"}`},
		"a number":                  {`{"n":12345678,"m":123456789,"big":12345678901234567890,"f":1.50}`, `{"n":"[DELETED USER]","m":123456789,"big":12345678901234567890,"f":1.50}`},
		"names of properties":       {`{"user_0001":1,"[DELETED USER]":2,"x":{"user_0001":null}}`, `{"[DELETED USER]#":1,"[DELETED USER]":2,"x":{"[DELETED USER]":null}}`},
		"letters of another script": {`{"a":"éuser_0001","b":"用户 user_0001"}`, `{"a":"éuser_0001","b":"用户 [DELETED USER]"}`},
	} {
		if x.Mentions([]byte(tt.in)) != true && tt.want != "" {
			t.Errorf("%s: Mentions says no", name)
		}
		parse := func(s string) (out map[string]any) {
			dec := json.NewDecoder(strings.NewReader(s))
			dec.UseNumber()
			if err := dec.Decode(&out); err != nil {
				t.Fatal(err)
			}
			return out
		}
		want, changes := tt.in, false
		if tt.want != "" {
			want, changes = tt.want, true
		}
		got, changed := x.Erase(Event{EventID: "e", SubjectID: "other", Properties: parse(tt.in)})
		if changed != changes || !reflect.DeepEqual(got.Properties, parse(want)) || got.EventID != "e" || got.SubjectID != "other" {
			t.Errorf("%s = %v, %+v\nwant %v, %s", name, changed, got, changes, want)
		}
	}
	got, changed := x.Erase(Event{EventID: "invite:user_0001:other", SubjectID: "other", OrgID: "u1", Source: "job of user_0001"})
	if !changed || !strings.HasPrefix(got.EventID, ErasedPrefix) || got.OrgID != "" || got.Source != "job of [DELETED USER]" {
		t.Errorf("another's event = %+v", got)
	}
}

func TestErasedEventKeepsItsNewID(t *testing.T) {
	e := NewErasure("shop", "user_0001", time.Now())
	x := NewEraser([]Erasure{e}, nil)
	ev := Event{EventID: "till:evt_1", SubjectID: "user_0001", Source: "client:web of user_0001"}
	once, _ := x.Erase(ev)
	again, _ := x.Erase(ev)
	if once.EventID != again.EventID || once.SubjectID != e.Replacement || once.Source != ClientSource {
		t.Errorf("%+v, then %+v", once, again)
	}
	if _, changed := x.Erase(once); changed {
		t.Error("an erased event changed again")
	}
	other, _ := NewEraser([]Erasure{NewErasure("shop", "user_0001", time.Now())}, nil).Erase(ev)
	if other.EventID == once.EventID || other.SubjectID == once.SubjectID {
		t.Error("the replacements can be made again from the ID")
	}
}

// Events under an anonymous ID are of whoever had it when they came.
func TestEraserKeepsToTheTimeOfAVisitor(t *testing.T) {
	hour := func(h int) time.Time { return time.Date(2026, 12, 25, h, 0, 0, 0, time.UTC) }
	e := NewErasure("shop", "user_0001", hour(6))
	x := NewEraser([]Erasure{e}, []ErasedVisitor{{ErasureID: e.ID, AnonymousID: "device", Replacement: "erased:v", Since: hour(2), LinkedAt: hour(4), Until: hour(6)}})
	for _, tt := range []struct {
		came               int
		subject, anonymous string
	}{{1, "", "device"}, {2, "", "device"}, {3, e.Replacement, ""}, {4, e.Replacement, ""}, {5, "", "erased:v"}, {6, "", "erased:v"}, {7, "", "device"}} {
		ev := Event{EventID: "e", AnonymousID: "device", ReceivedAt: hour(tt.came)}
		got, changed := x.Erase(ev)
		if theirs := tt.anonymous != "device"; changed != theirs || x.Theirs(ev) != theirs || got.SubjectID != tt.subject || got.AnonymousID != tt.anonymous {
			t.Errorf("at %d: %+v, %v", tt.came, got, changed)
		}
	}
	if ev := (Event{EventID: "e", AnonymousID: "device", SubjectID: "other", ReceivedAt: hour(5)}); x.Theirs(ev) {
		t.Error("another's event on the device is taken for the user's")
	}
}

// What a platform event keeps does not say who the user is.
func TestErasedPlatformEventSaysNotWho(t *testing.T) {
	x := NewEraser([]Erasure{NewErasure("shop", "user_0001", time.Now())}, nil)
	got, _ := x.Erase(Event{EventID: "ward:1", Name: "ward.user.updated", Source: "platform:ward", SubjectID: "user_0001", Properties: map[string]any{
		"email": "ada@example.com", "phone": "+15550100", "name": "Ada", "email_verified": true, "status": "active",
	}})
	if want := map[string]any{"email_verified": true, "status": "active"}; !reflect.DeepEqual(got.Properties, want) {
		t.Errorf("properties = %v, want %v", got.Properties, want)
	}
}

func TestErasedUntilIsAFullHour(t *testing.T) {
	for _, at := range []time.Time{time.Date(2026, 12, 25, 6, 0, 0, 0, time.UTC), time.Date(2026, 12, 25, 6, 59, 59, 999, time.UTC)} {
		if got := ErasedUntil(at); !got.Equal(time.Date(2026, 12, 25, 7, 0, 0, 0, time.UTC)) {
			t.Errorf("ErasedUntil(%v) = %v", at, got)
		}
	}
}
