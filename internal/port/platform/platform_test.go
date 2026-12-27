package platform

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/dove"
	lark "github.com/luminyra/lark/event"
	evdomain "github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/domain/fault"
	"github.com/luminyra/mast/internal/testkit/static"
	murmur "github.com/luminyra/murmur/event"
	till "github.com/luminyra/till/event"
	ward "github.com/luminyra/ward/event"
)

var at = time.Date(2026, 12, 23, 1, 2, 3, 0, time.UTC)

func message(t *testing.T, body any) dove.Message {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return dove.Message{ID: "m1", Payload: b, Time: at.Add(time.Hour)}
}

func TestDecode(t *testing.T) {
	user := ward.User{UserID: "u1", Email: "ada@example.com", Username: "ada", DisplayName: "Ada", EmailVerified: true}
	payment := till.Payment{ID: "pay_1", CustomerID: "u1", Purpose: "order", Amount: 4999, Currency: "usd", Status: "succeeded", Description: "for ada@example.com"}
	sub := till.Subscription{ID: "sub_1", CustomerID: "u1", PlanID: "pro", Status: "active"}
	conv := lark.Conversation{AppID: "shop", ConversationID: 1 << 60, ConversationType: lark.Group}
	for name, tt := range map[string]struct {
		source string
		body   any
		want   evdomain.Event
	}{
		"user": {"ward", ward.Message[ward.UserData]{Type: ward.UserCreated, Timestamp: at, Data: ward.UserData{AppID: "shop", User: user}}, evdomain.Event{
			Name: "ward.user.created", SubjectID: "u1",
			Properties: map[string]any{"email_verified": true, "disabled": false},
		}},
		"deleted": {"ward", ward.Message[ward.UserData]{Type: ward.UserDeleted, Timestamp: at, Data: ward.UserData{AppID: "shop", User: ward.User{UserID: "u1"}}}, evdomain.Event{
			Name: "ward.user.deleted", SubjectID: "u1",
		}},
		"session": {"ward", ward.Message[ward.SessionData]{Type: ward.SessionEnded, Timestamp: at, Data: ward.SessionData{
			AppID: "shop", UserID: "u1", SessionID: "s1", Reason: ward.ReasonLogout, Device: ward.Device{Platform: "ios", Name: "Ada's phone", AppVersion: "1.2"},
		}}, evdomain.Event{
			Name: "ward.session.ended", SubjectID: "u1",
			Properties: map[string]any{"session_id": "s1", "reason": "logout", "platform": "ios", "app_version": "1.2"},
		}},
		"machine": {"ward", ward.Message[ward.MachineData]{Type: ward.MachineUpdated, Timestamp: at, Data: ward.MachineData{
			AppID: "shop", Machine: ward.Machine{MachineID: "machine_1", Kind: "agent", OwnerUserID: "u1", OrganizationID: "o1", Disabled: true},
		}}, evdomain.Event{
			Name: "ward.machine.updated", SubjectID: "machine_1", OrgID: "o1",
			Properties: map[string]any{"kind": "agent", "disabled": true},
		}},
		"payment": {"till", till.Message[till.PaymentData]{Type: till.PaymentSucceeded, Timestamp: at, Data: till.PaymentData{AppID: "shop", UserID: "u1", Payment: payment}}, evdomain.Event{
			Name: "till.payment.succeeded", SubjectID: "u1", Value: new(4999.0),
			Properties: map[string]any{"payment_id": "pay_1", "purpose": "order", "currency": "usd", "status": "succeeded"},
		}},
		"refund": {"till", till.Message[till.RefundData]{Type: till.RefundSucceeded, Timestamp: at, Data: till.RefundData{AppID: "shop", UserID: "u1",
			Refund: till.Refund{ID: "re_1", Amount: 100, Currency: "usd", Status: "succeeded"}, Payment: payment,
		}}, evdomain.Event{
			Name: "till.refund.succeeded", SubjectID: "u1", Value: new(100.0),
			Properties: map[string]any{"refund_id": "re_1", "payment_id": "pay_1", "currency": "usd", "status": "succeeded"},
		}},
		"subscription": {"till", till.Message[till.SubscriptionData]{Type: till.SubscriptionCreated, Timestamp: at, Data: till.SubscriptionData{AppID: "shop", UserID: "u1", Subscription: sub}}, evdomain.Event{
			Name: "till.subscription.created", SubjectID: "u1",
			Properties: map[string]any{"subscription_id": "sub_1", "plan_id": "pro", "status": "active", "cancel_at_period_end": false},
		}},
		"unpaid invoice": {"till", till.Message[till.InvoiceData]{Type: till.InvoicePaymentFailed, Timestamp: at, Data: till.InvoiceData{AppID: "shop", UserID: "u1",
			Invoice: till.Invoice{ID: "in_1", AmountDue: 900, Currency: "usd", Status: "open", AttemptCount: 2}, Subscription: sub,
		}}, evdomain.Event{
			Name: "till.invoice.payment_failed", SubjectID: "u1", Value: new(900.0),
			Properties: map[string]any{"invoice_id": "in_1", "subscription_id": "sub_1", "plan_id": "pro", "currency": "usd", "status": "open", "attempt_count": 2},
		}},
		"chat message": {"lark", lark.Message[lark.MessageData]{Type: lark.MessageCreated, Timestamp: at, Data: lark.MessageData{
			Conversation: conv, MessageID: 7, SenderID: "u1", Kind: lark.Text, Content: &lark.Content{Text: "hello"},
		}}, evdomain.Event{
			Name: "lark.message.created", SubjectID: "u1",
			Properties: map[string]any{"conversation_id": "1152921504606846976", "conversation_type": "group", "message_id": "7", "kind": "text"},
		}},
		"group members": {"lark", lark.Message[lark.MembersData]{Type: lark.MembersRemoved, Timestamp: at, Data: lark.MembersData{
			Conversation: conv, ActorID: "u1", UserIDs: []string{"u2", "u3"}, Reason: lark.Removed,
		}}, evdomain.Event{
			Name: "lark.members.removed", SubjectID: "u1",
			Properties: map[string]any{"conversation_id": "1152921504606846976", "conversation_type": "group", "member_count": 2, "reason": "removed", "role": ""},
		}},
		"nobody's": {"lark", lark.Message[lark.ConversationData]{Type: lark.ConversationAttributesChanged, Timestamp: at, Data: lark.ConversationData{
			Conversation: conv, Name: "Ada's group",
		}}, evdomain.Event{
			Name: "lark.conversation.attributes_changed", SubjectID: "system:lark",
			Properties: map[string]any{"conversation_id": "1152921504606846976", "conversation_type": "group", "member_count": 0},
		}},
		"last subscription": {"till", till.Message[till.SubscriptionData]{Type: till.SubscriptionCancellationNeeded, Timestamp: at, Data: till.SubscriptionData{AppID: "shop", UserID: "u1", Subscription: sub}}, evdomain.Event{
			Name: "till.subscription.cancellation_needed", SubjectID: "u1",
			Properties: map[string]any{"subscription_id": "sub_1", "plan_id": "pro", "status": "active", "cancel_at_period_end": false},
		}},
		"reported messages": {"lark", lark.Message[lark.ReportData]{Type: lark.ReportCreated, Timestamp: at, Data: lark.ReportData{
			Conversation: conv, ReportID: 1 << 60, Kind: "spam", ReporterID: "u1", UserIDs: []string{"u2", "u3"}, MessageCount: 4,
		}}, evdomain.Event{
			Name: "lark.report.created", SubjectID: "u1",
			Properties: map[string]any{"conversation_id": "1152921504606846976", "conversation_type": "group", "report_id": "1152921504606846976", "kind": "spam", "message_count": 4, "member_count": 2, "outcome": ""},
		}},
		"settled messages": {"lark", lark.Message[lark.ReportData]{Type: lark.ReportSettled, Timestamp: at, Data: lark.ReportData{
			Conversation: conv, ReportID: 5, Kind: "spam", UserIDs: []string{"u2"}, MessageCount: 1, Outcome: lark.Upheld, RecalledCount: 1, SilencedIDs: []string{"u2"},
		}}, evdomain.Event{
			Name: "lark.report.settled", SubjectID: "system:lark",
			Properties: map[string]any{"conversation_id": "1152921504606846976", "conversation_type": "group", "report_id": "5", "kind": "spam", "message_count": 1, "member_count": 1, "outcome": "upheld"},
		}},
		"post": {"murmur", murmur.Message[murmur.PostData]{Type: murmur.PostDeleted, Timestamp: at, Data: murmur.PostData{
			AppID: "shop", PostID: "p1", AuthorID: "u1", UserID: "u1", Visibility: murmur.Everyone, Refs: []murmur.Ref{{Kind: "event", ID: "7"}},
			Attachments: []murmur.Attachment{{Key: "u1/1.webp"}}, DeletedBy: murmur.ByBackend, Reason: "rude to Ada",
		}}, evdomain.Event{
			Name: "murmur.post.deleted", SubjectID: "u1",
			Properties: map[string]any{"post_id": "p1", "visibility": "everyone", "attachment_count": 1, "deleted_by": "backend"},
		}},
		"comment": {"murmur", murmur.Message[murmur.CommentData]{Type: murmur.CommentCreated, Timestamp: at, Data: murmur.CommentData{
			AppID: "shop", CommentID: "c1", PostID: "p1", PostAuthorID: "u2", AuthorID: "u1", UserID: "u1", ReplyTo: "c0", ReplyToAuthorID: "u3",
		}}, evdomain.Event{
			Name: "murmur.comment.created", SubjectID: "u1",
			Properties: map[string]any{"comment_id": "c1", "post_id": "p1", "reply": true, "deleted_by": ""},
		}},
		"reaction": {"murmur", murmur.Message[murmur.ReactionData]{Type: murmur.ReactionAdded, Timestamp: at, Data: murmur.ReactionData{
			AppID: "shop", PostID: "p1", PostAuthorID: "u2", UserID: "u1", Reaction: "like",
		}}, evdomain.Event{
			Name: "murmur.reaction.added", SubjectID: "u1", Properties: map[string]any{"post_id": "p1", "reaction": "like"},
		}},
		"reported post": {"murmur", murmur.Message[murmur.ReportData]{Type: murmur.ReportCreated, Timestamp: at, Data: murmur.ReportData{
			AppID: "shop", CaseID: "k1", ReportID: "r1", UserID: "u1", PostID: "p1", AuthorID: "u2", Kind: "spam",
		}}, evdomain.Event{
			Name: "murmur.report.created", SubjectID: "u1",
			Properties: map[string]any{"case_id": "k1", "post_id": "p1", "comment_id": "", "kind": "spam"},
		}},
		"settled post": {"murmur", murmur.Message[murmur.SettledData]{Type: murmur.ReportSettled, Timestamp: at, Data: murmur.SettledData{
			AppID: "shop", CaseID: "k1", PostID: "p1", AuthorID: "u2", UserID: "u2", Resolution: murmur.TakenDown, Reason: "rude to Ada", ReportCount: 3,
		}}, evdomain.Event{
			Name: "murmur.report.settled", SubjectID: "u2",
			Properties: map[string]any{"case_id": "k1", "post_id": "p1", "comment_id": "", "resolution": "taken_down", "report_count": int64(3)},
		}},
	} {
		tt.want.EventID, tt.want.AppID, tt.want.Source, tt.want.OccurredAt = tt.source+":m1", "shop", "platform:"+tt.source, at
		got, err := Decode(tt.source, message(t, tt.body))
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s = %+v, %v\nwant %+v", name, got, err, tt.want)
		}
	}
}

// The types of the event packages that go.mod requires. A type that a
// service adds later is skipped until it is added here and to decode.go.
func TestDecodeKnowsEveryType(t *testing.T) {
	types := map[string][]string{
		"ward": {
			"user.created", "user.updated", "user.deleted", "session.ended", "session.push_tokens_changed",
			"machine.created", "machine.updated", "machine.deleted",
		},
		"till": {
			"payment.succeeded", "payment.failed", "payment.canceled", "payment.disputed", "refund.succeeded", "refund.failed",
			"subscription.created", "subscription.updated", "subscription.canceled", "subscription.trial_ending",
			"subscription.cancellation_needed",
			"invoice.paid", "invoice.payment_failed",
		},
		"lark": {
			"message.created", "message.edited", "message.recalled", "members.added", "members.removed", "members.role_changed",
			"conversation.created", "conversation.updated", "conversation.disbanded", "conversation.attributes_changed",
			"report.created", "report.settled",
		},
		"murmur": {
			"post.created", "post.deleted", "comment.created", "comment.deleted", "reaction.added", "report.created", "report.settled",
		},
	}
	for source, list := range types {
		for _, typ := range list {
			ev, err := Decode(source, message(t, map[string]any{"type": typ, "data": map[string]any{"appId": "shop"}}))
			if err != nil || ev.Name != source+"."+typ {
				t.Errorf("%s of %s = %+v, %v", typ, source, ev, err)
			}
		}
	}
}

func TestDecodeRefuses(t *testing.T) {
	for name, tt := range map[string]struct {
		source, body string
		want         error
	}{
		"a type of the future": {"ward", `{"type":"user.promoted","data":{"appId":"shop"}}`, errUnknownType("user.promoted")},
		"no type":              {"till", `{"data":{"appId":"shop"}}`, nil},
		"a reaction":           {"lark", `{"type":"message.reaction_added","data":{"appId":"shop"}}`, errNotTaken},
		"not JSON":             {"till", `oops`, nil},
		"other data":           {"till", `{"type":"payment.succeeded","data":{"appId":"shop","payment":{"amount":"49.99"}}}`, nil},
		"no app":               {"lark", `{"type":"message.created","data":{}}`, nil},
	} {
		_, err := Decode(tt.source, dove.Message{ID: "m1", Payload: []byte(tt.body)})
		if err == nil || tt.want != nil && !errors.Is(err, tt.want) {
			t.Errorf("%s = %v", name, err)
		}
	}
	// Those that are not in Platforms an app could forge.
	if s := Sources(); !slices.Equal(s, evdomain.Platforms) {
		t.Errorf("Sources = %s, want %s", s, evdomain.Platforms)
	}
}

// deletion records whom ward says was deleted.
type deletion struct {
	Events
	app, user string
	told      evdomain.Event
	err       error
}

func (d *deletion) DeleteUser(_ context.Context, app, user string, told evdomain.Event) (bool, error) {
	d.app, d.user, d.told = app, user, told
	return true, d.err
}

func (d *deletion) AppDeleted(_ context.Context, m ward.Message[ward.AppData]) error {
	d.app = m.Data.AppID
	return d.err
}

// A deleted app is told of whether or not mast serves it: what an earlier try left
// of it goes too. Of another service it is a type like any other.
func TestDeletedApp(t *testing.T) {
	gone := message(t, ward.Message[ward.AppData]{Type: ward.AppDeleted, Timestamp: at, Data: ward.AppData{AppID: "blog"}})
	for _, fail := range []error{nil, errors.New("the database is away")} {
		d := &deletion{err: fail}
		if err := handler(SourceConfig{Name: "ward"}, d, static.New("shop"), slog.New(slog.DiscardHandler))(t.Context(), gone); !errors.Is(err, fail) || d.app != "blog" {
			t.Errorf("%v, told of %q", err, d.app)
		}
	}
	d := &deletion{}
	if err := handler(SourceConfig{Name: "till"}, d, static.New("shop"), slog.New(slog.DiscardHandler))(t.Context(), gone); err != nil || d.app != "" {
		t.Errorf("of till: %v, told of %q", err, d.app)
	}
}

// A deleted user is deleted, in the apps that mast serves alone. What fails
// is tried again, unless no retry would help.
func TestDeletedUser(t *testing.T) {
	gone := func(app, user string) dove.Message {
		return message(t, ward.Message[ward.UserData]{Type: ward.UserDeleted, Timestamp: at, Data: ward.UserData{AppID: app, User: ward.User{UserID: user}}})
	}
	away := errors.New("the database is away")
	for name, tt := range map[string]struct {
		msg      dove.Message
		fail     error
		user     string
		retrying bool
	}{
		"deleted":     {gone("shop", "u1"), nil, "u1", false},
		"another app": {gone("blog", "u1"), nil, "", false},
		"failed":      {gone("shop", "u1"), away, "u1", true},
		"turned off":  {gone("off", "u1"), nil, "u1", false},
		"no user":     {gone("shop", ""), fault.Invalid("no user", nil), "system:ward", false},
	} {
		d := &deletion{err: tt.fail}
		apps := static.New("shop", "off")
		apps.Off = []string{"off"}
		err := handler(SourceConfig{Name: "ward"}, d, apps, slog.New(slog.DiscardHandler))(t.Context(), tt.msg)
		if (err != nil) != tt.retrying || d.user != tt.user || tt.user != "" && (d.app != "shop" && d.app != "off" || d.told.EventID != "ward:m1" || !d.told.OccurredAt.Equal(at) || d.told.Env != "prod") {
			t.Errorf("%s = %v, %+v", name, err, d)
		}
	}
}

// What the platform tells of an app that is turned off is not counted, but for
// who was deleted. Ingesting would panic here.
func TestAnAppThatIsTurnedOff(t *testing.T) {
	apps := static.New("shop")
	apps.Off = []string{"shop"}
	created := message(t, ward.Message[ward.UserData]{Type: ward.UserCreated, Timestamp: at, Data: ward.UserData{AppID: "shop", User: ward.User{UserID: "u1"}}})
	if err := handler(SourceConfig{Name: "ward"}, nil, apps, slog.New(slog.DiscardHandler))(t.Context(), created); err != nil {
		t.Error(err)
	}
}

// A type that a service added later is no event given up: the log names it
// once, in words that an alert on lost events does not match. What cannot be
// read is still told of each time.
func TestUnknownTypes(t *testing.T) {
	var log strings.Builder
	h := handler(SourceConfig{Name: "till"}, nil, static.New("shop"), slog.New(slog.NewTextHandler(&log, nil)))
	for _, body := range []string{`{"type":"payout.sent"}`, `{"type":"payout.sent"}`, `{"type":"payout.failed"}`, `{}`, `oops`} {
		if err := h(t.Context(), dove.Message{ID: "m1", Payload: []byte(body)}); err != nil {
			t.Errorf("%s: %v", body, err)
		}
	}
	for want, n := range map[string]int{
		`level=INFO msg="platform event type not known to this version" type=payout.sent`:   1,
		`level=INFO msg="platform event type not known to this version" type=payout.failed`: 1,
		`level=WARN msg="platform event skipped"`:                                           2,
	} {
		if got := strings.Count(log.String(), want); got != n {
			t.Errorf("%d times %s, want %d in\n%s", got, want, n, log.String())
		}
	}
}
