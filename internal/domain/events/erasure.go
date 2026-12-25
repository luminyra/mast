package events

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// ErasedPrefix starts what stands for a deleted user, their visitor and their
// events. The rest is random, or made with a secret that is forgotten.
const ErasedPrefix = "erased:"

// deletedUser stands for a deleted user in what is told of others.
const deletedUser = "[DELETED USER]"

// Erasure is the deletion of one user of an app from the stored events. It is
// itself deleted when it is done, and nothing then tells whose Replacement
// was.
type Erasure struct {
	ID        string
	AppID     string
	SubjectID string
	// Replacement is the subject that the user's events get. It is the same
	// for all of them but those of when they came and went, so that whatever
	// counts people counts as before.
	Replacement string
	// Secret makes the new IDs of the events, the same ones in every copy.
	Secret []byte
	// At is when the user was deleted.
	At time.Time
}

// ErasedVisitor is an anonymous ID of a deleted user, in what was received
// after Since and until the user was deleted, at Until.
type ErasedVisitor struct {
	ErasureID   string
	AppID       string
	AnonymousID string
	// Replacement is the anonymous ID that events get which are nobody's:
	// those that came after LinkedAt, which is zero for an ID that was never
	// linked. The user's get no other.
	Replacement            string
	Since, LinkedAt, Until time.Time
}

// NewErasure starts the deletion of subjectID, a user of app.
func NewErasure(app, subjectID string, at time.Time) Erasure {
	secret := make([]byte, sha256.Size)
	_, _ = rand.Read(secret)
	return Erasure{ID: rand.Text(), AppID: app, SubjectID: subjectID, Replacement: NewReplacement(), Secret: secret, At: at}
}

// NewReplacement returns an ID that nobody had.
func NewReplacement() string { return ErasedPrefix + rand.Text() }

// The events that say when a user came and went. The first of these is no
// secret to who knows the user's ID, which has the millisecond in it when ward
// made it.
const (
	UserCreated = "ward.user.created"
	UserDeleted = "ward.user.deleted"
)

// ClientIDPrefix starts the ID of every event that a browser or an app sent
// with the access token of user, or without one under anonymousID.
func ClientIDPrefix(user, anonymousID string) string {
	sender := "user\x00" + user
	if user == "" {
		sender = "visitor\x00" + anonymousID
	}
	// A digest, for an anonymous ID can be long and have any characters.
	sum := sha256.Sum256([]byte(sender))
	return ClientSource + ":" + base64.RawURLEncoding.EncodeToString(sum[:12]) + ":"
}

// ErasedUntil returns up to when an event under an anonymous ID of a user who
// was deleted at at counts as late. It is a full hour, for what is kept of
// that ID must not tell when they were deleted.
func ErasedUntil(at time.Time) time.Time { return at.UTC().Truncate(time.Hour).Add(time.Hour) }

// Eraser deletes users of one app from events.
type Eraser struct {
	users    map[string]Erasure
	byID     map[string]Erasure
	visitors map[string][]ErasedVisitor
	ids      []string
	measured []Measured
}

// Measured is what an experiment that is under way counts: the events named
// Name in Env from From on.
type Measured struct {
	Env, Name string
	From      time.Time
}

// Keep has the measured events stay with the user's others: the experiment
// counts them by who was in it.
func (x *Eraser) Keep(measured []Measured) { x.measured = measured }

// apart reports whether an event of a user gets a subject of its own. Those
// that say when the user came and went do: whoever knows that must not get
// from there to the rest of what the user did.
func (x *Eraser) apart(e Event) bool {
	return (e.Name == UserCreated || e.Name == UserDeleted) &&
		!slices.ContainsFunc(x.measured, func(m Measured) bool { return m.Env == e.Env && m.Name == e.Name && !e.OccurredAt.Before(m.From) })
}

// NewEraser returns an Eraser of the users that erasures are of.
func NewEraser(erasures []Erasure, visitors []ErasedVisitor) *Eraser {
	x := &Eraser{users: map[string]Erasure{}, byID: map[string]Erasure{}, visitors: map[string][]ErasedVisitor{}}
	for _, e := range erasures {
		x.users[e.SubjectID] = e
		x.byID[e.ID] = e
	}
	for _, v := range visitors {
		if _, ok := x.byID[v.ErasureID]; ok {
			x.visitors[v.AnonymousID] = append(x.visitors[v.AnonymousID], v)
		}
	}
	x.ids = slices.Sorted(maps.Keys(x.users))
	return x
}

// Erase returns e without the users, and whether it had any of them.
//
// An event of theirs keeps when it occurred, its name, environment and value,
// and the properties that mast itself counts by or knows to be harmless, which
// are the ones of kept. So does one of nobody that came under their anonymous
// ID. In another's event their ID is struck out where it is mentioned. Their
// events share one subject, but for those that are apart.
func (x *Eraser) Erase(e Event) (Event, bool) {
	if u, ok := x.users[e.SubjectID]; ok {
		if x.apart(e) {
			return u.erase(e, u.own("subject", e.EventID), ""), true
		}
		return u.erase(e, u.Replacement, ""), true
	}
	if v, ok := x.visitor(e); ok {
		u := x.byID[v.ErasureID]
		if e.ReceivedAt.After(v.LinkedAt) {
			return u.erase(e, "", v.Replacement), true
		}
		return u.erase(e, u.Replacement, ""), true
	}
	return x.strike(e)
}

// Theirs reports whether e is an event of one of the users, or of nobody
// under their anonymous ID, rather than another's.
func (x *Eraser) Theirs(e Event) bool {
	_, user := x.users[e.SubjectID]
	_, visitor := x.visitor(e)
	return user || visitor
}

// visitor returns whose anonymous ID e came under, if e says no more of who
// it is of.
func (x *Eraser) visitor(e Event) (ErasedVisitor, bool) {
	if e.SubjectID != "" {
		return ErasedVisitor{}, false
	}
	for _, v := range x.visitors[e.AnonymousID] {
		if e.ReceivedAt.After(v.Since) && !e.ReceivedAt.After(v.Until) {
			return v, true
		}
	}
	return ErasedVisitor{}, false
}

func (u Erasure) erase(e Event, subject, anonymous string) Event {
	e.EventID = u.eventID(e.EventID)
	e.SubjectID, e.AnonymousID, e.OrgID = subject, anonymous, ""
	e.Properties = kept(e)
	switch {
	case strings.HasPrefix(e.Source, PlatformSource):
	case e.Source == ClientSource, strings.HasPrefix(e.Source, ClientSource+":"):
		e.Source = ClientSource
	default:
		e.Source = ""
	}
	return e
}

// eventID is the new ID of the event that has id. One of till or of a client
// leads back to the user. It is the same each time, so that an event in two
// places still is one.
func (u Erasure) eventID(id string) string {
	if strings.HasPrefix(id, ErasedPrefix) {
		return id
	}
	return u.own("event", id)
}

// own makes an ID for the event that has id, of the kind that what says.
func (u Erasure) own(what, id string) string {
	mac := hmac.New(sha256.New, u.Secret)
	mac.Write([]byte(what + "\x00" + id))
	return ErasedPrefix + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:18])
}

// platformKept are the properties of platform events that say nothing of who
// the user is, nor name anything that another service could look up.
var platformKept = []string{
	"app_version", "attachment_count", "attempt_count", "cancel_at_period_end", "conversation_type", "currency", "deleted_by", "disabled", "email_verified",
	"kind", "member_count", "message_count", "outcome", "phone_verified", "plan_id", "platform", "provider_count", "reaction", "reason", "reply", "report_count",
	"resolution", "role", "status", "visibility",
}

// kept returns the properties of e that stay when its user is deleted. What an
// app put into its own events may be anything, so all of that goes.
func kept(e Event) map[string]any {
	var names []string
	switch {
	case e.Name == ExposureEventName:
		names = []string{"flag", "variant"}
	case strings.HasPrefix(e.Source, PlatformSource):
		names = platformKept
	}
	var out map[string]any
	for _, name := range names {
		if v, ok := e.Properties[name]; ok {
			if out == nil {
				out = map[string]any{}
			}
			out[name] = v
		}
	}
	return out
}

// strike takes the IDs of the users out of another's event.
func (x *Eraser) strike(e Event) (Event, bool) {
	changed := false
	if _, ok := x.users[e.OrgID]; ok {
		e.OrgID, changed = "", true
	}
	for _, id := range x.ids {
		if mentions(e.EventID, id) {
			e.EventID, changed = x.users[id].eventID(e.EventID), true
		}
	}
	if s, ok := x.text(e.Source, false); ok {
		e.Source, changed = s, true
	}
	if len(e.Properties) > 0 {
		if v, ok := x.value(e.Properties, ""); ok {
			e.Properties, changed = v.(map[string]any), true
		}
	}
	return e, changed
}

// value returns the copy of v, a property named key or an item of it, without
// the users, and whether it differs.
func (x *Eraser) value(v any, key string) (any, bool) {
	switch v := v.(type) {
	case string:
		return x.text(v, isCode(key))
	case json.Number:
		if s, ok := x.text(v.String(), isCode(key)); ok {
			return s, true
		}
		return v, false
	case []any:
		out, changed := make([]any, len(v)), false
		for i, item := range v {
			c := false
			out[i], c = x.value(item, key)
			changed = changed || c
		}
		return out, changed
	case map[string]any:
		out, changed := make(map[string]any, len(v)), false
		for _, k := range slices.Sorted(maps.Keys(v)) {
			item, c := x.value(v[k], k)
			name, renamed := x.text(k, false)
			for renamed && (v[name] != nil || out[name] != nil) {
				name += "#"
			}
			out[name] = item
			changed = changed || c || renamed
		}
		return out, changed
	}
	return v, false
}

// text returns s without the users. Where s is no identifier, a short ID is
// taken for whatever else has those few characters, such as a quantity.
func (x *Eraser) text(s string, identifier bool) (string, bool) {
	changed := false
	for _, id := range x.ids {
		switch {
		case s == id && (identifier || long(id)):
			return deletedUser, true
		case mentions(s, id):
			s, changed = replaceWord(s, id, deletedUser), true
		}
	}
	return s, changed
}

// Mentions reports whether text, the JSON of properties, may have a user's ID.
func (x *Eraser) Mentions(text []byte) bool {
	return slices.ContainsFunc(x.ids, func(id string) bool {
		quoted, err := json.Marshal(id)
		return err != nil || bytes.Contains(text, quoted[1:len(quoted)-1]) || bytes.Contains(text, []byte(id))
	})
}

// long reports whether id can be told from other text by itself.
func long(id string) bool { return len(id) >= 8 }

// mentions reports whether id stands in s as a word of its own.
func mentions(s, id string) bool { return long(id) && replaceWord(s, id, "") != s }

func replaceWord(s, word, by string) string {
	var out strings.Builder
	from := 0
	for i := 0; ; {
		at := strings.Index(s[i:], word)
		if at < 0 {
			break
		}
		start, end := i+at, i+at+len(word)
		before, _ := utf8.DecodeLastRuneInString(s[:start])
		after, _ := utf8.DecodeRuneInString(s[end:])
		if start > 0 && wordly(before) || end < len(s) && wordly(after) {
			_, size := utf8.DecodeRuneInString(s[start:])
			i = start + size
			continue
		}
		out.WriteString(s[from:start])
		out.WriteString(by)
		from, i = end, end
	}
	if from == 0 {
		return s
	}
	out.WriteString(s[from:])
	return out.String()
}

func wordly(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
