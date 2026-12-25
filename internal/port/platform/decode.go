package platform

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/luminyra/dove"
	lark "github.com/luminyra/lark/event"
	evdomain "github.com/luminyra/mast/internal/domain/events"
	murmur "github.com/luminyra/murmur/event"
	till "github.com/luminyra/till/event"
	ward "github.com/luminyra/ward/event"
)

// sources are the services whose events mast takes, by name.
var sources = map[string]struct {
	prefix string // of the subjects it publishes on, unless configured
	decode func(typ string, body []byte) (evdomain.Event, error)
}{
	"ward":   {ward.DefaultSubjectPrefix, decodeWard},
	"till":   {till.DefaultSubjectPrefix, decodeTill},
	"lark":   {lark.DefaultSubjectPrefix, decodeLark},
	"murmur": {murmur.DefaultSubjectPrefix, decodeMurmur},
}

// Sources names the services whose events mast takes.
func Sources() []string { return slices.Sorted(maps.Keys(sources)) }

// errUnknownType marks an event of a type that came after this version of
// mast.
type errUnknownType string

func (t errUnknownType) Error() string { return fmt.Sprintf("unknown event type %q", string(t)) }

// errNotTaken marks an event of a type that mast leaves out on purpose.
var errNotTaken = errors.New("event type not taken")

// Decode returns the event of source in msg as mast stores it, named after
// both: till.payment.succeeded. Its subject is the user it is about, or
// system:<source> when it is nobody's. Its properties leave out who the
// user is and what they wrote.
func Decode(source string, msg dove.Message) (evdomain.Event, error) {
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(msg.Payload, &head); err != nil {
		return evdomain.Event{}, err
	}
	if head.Type == "" {
		return evdomain.Event{}, errors.New("no event type")
	}
	ev, err := sources[source].decode(head.Type, msg.Payload)
	if err != nil {
		return evdomain.Event{}, fmt.Errorf("%q: %w", head.Type, err)
	}
	if ev.AppID == "" {
		return evdomain.Event{}, fmt.Errorf("%q: no app", head.Type)
	}
	if ev.SubjectID == "" {
		ev.SubjectID = "system:" + source
	}
	ev.EventID = source + ":" + msg.ID
	ev.Name = source + "." + head.Type
	ev.Source = evdomain.PlatformSource + source
	return ev, nil
}

func decodeWard(typ string, body []byte) (evdomain.Event, error) {
	switch ward.Type(typ) {
	case ward.UserCreated, ward.UserUpdated, ward.UserDeleted:
		m, err := read[ward.Message[ward.UserData]](body)
		u := m.Data.User
		if ward.Type(typ) == ward.UserDeleted {
			return event(m.Data.AppID, u.UserID, m.Timestamp, nil), err // ward tells nothing more of who is gone.
		}
		return event(m.Data.AppID, u.UserID, m.Timestamp, map[string]any{"email_verified": u.EmailVerified, "disabled": u.Disabled}), err
	case ward.SessionEnded:
		m, err := read[ward.Message[ward.SessionData]](body)
		d := m.Data
		return event(d.AppID, d.UserID, m.Timestamp, map[string]any{
			"session_id": d.SessionID, "reason": string(d.Reason), "platform": d.Device.Platform, "app_version": d.Device.AppVersion,
		}), err
	case ward.SessionPushTokensChanged:
		m, err := read[ward.Message[ward.PushTokensData]](body)
		d := m.Data
		return event(d.AppID, d.UserID, m.Timestamp, map[string]any{
			"session_id": d.SessionID, "provider_count": len(d.Providers),
		}), err
	case ward.MachineCreated, ward.MachineUpdated, ward.MachineDeleted:
		m, err := read[ward.Message[ward.MachineData]](body)
		d := m.Data.Machine
		ev := event(m.Data.AppID, d.MachineID, m.Timestamp, map[string]any{
			"kind": d.Kind, "disabled": d.Disabled,
		})
		ev.OrgID = d.OrganizationID
		return ev, err
	}
	return evdomain.Event{}, errUnknownType(typ)
}

// Amounts are the event's value, in the currency's smallest unit as till has
// them.
func decodeTill(typ string, body []byte) (evdomain.Event, error) {
	switch till.Type(typ) {
	case till.PaymentSucceeded, till.PaymentFailed, till.PaymentCanceled, till.PaymentDisputed:
		m, err := read[till.Message[till.PaymentData]](body)
		p := m.Data.Payment
		return worth(p.Amount, event(m.Data.AppID, p.CustomerID, m.Timestamp, map[string]any{
			"payment_id": p.ID, "purpose": p.Purpose, "currency": p.Currency, "status": p.Status,
		})), err
	case till.RefundSucceeded, till.RefundFailed:
		m, err := read[till.Message[till.RefundData]](body)
		r, p := m.Data.Refund, m.Data.Payment
		return worth(r.Amount, event(m.Data.AppID, p.CustomerID, m.Timestamp, map[string]any{
			"refund_id": r.ID, "payment_id": p.ID, "currency": r.Currency, "status": r.Status,
		})), err
	case till.SubscriptionCreated, till.SubscriptionUpdated, till.SubscriptionCanceled, till.SubscriptionTrialEnding, till.SubscriptionCancellationNeeded:
		m, err := read[till.Message[till.SubscriptionData]](body)
		s := m.Data.Subscription
		return event(m.Data.AppID, s.CustomerID, m.Timestamp, map[string]any{
			"subscription_id": s.ID, "plan_id": s.PlanID, "status": s.Status, "cancel_at_period_end": s.CancelAtPeriodEnd,
		}), err
	case till.InvoicePaid, till.InvoicePaymentFailed:
		m, err := read[till.Message[till.InvoiceData]](body)
		i, s := m.Data.Invoice, m.Data.Subscription
		amount := i.AmountPaid
		if till.Type(typ) == till.InvoicePaymentFailed {
			amount = i.AmountDue
		}
		return worth(amount, event(m.Data.AppID, s.CustomerID, m.Timestamp, map[string]any{
			"invoice_id": i.ID, "subscription_id": s.ID, "plan_id": s.PlanID, "currency": i.Currency, "status": i.Status, "attempt_count": i.AttemptCount,
		})), err
	}
	return evdomain.Event{}, errUnknownType(typ)
}

func decodeLark(typ string, body []byte) (evdomain.Event, error) {
	switch lark.Type(typ) {
	case lark.MessageCreated:
		m, err := read[lark.Message[lark.MessageData]](body)
		d := m.Data
		return chat(d.Conversation, d.SenderID, m.Timestamp, map[string]any{
			"message_id": strconv.FormatInt(d.MessageID, 10), "kind": string(d.Kind),
		}), err
	case lark.MessageEdited, lark.MessageRecalled:
		m, err := read[lark.Message[lark.MessageChangeData]](body)
		d := m.Data
		return chat(d.Conversation, d.ActorID, m.Timestamp, map[string]any{
			"target_seq": strconv.FormatInt(d.TargetSeq, 10),
		}), err
	case lark.MembersAdded, lark.MembersRemoved, lark.MembersRoleChanged:
		m, err := read[lark.Message[lark.MembersData]](body)
		d := m.Data
		return chat(d.Conversation, d.ActorID, m.Timestamp, map[string]any{
			"member_count": len(d.UserIDs), "reason": string(d.Reason), "role": string(d.Role),
		}), err
	case lark.ConversationCreated, lark.ConversationUpdated, lark.ConversationDisbanded, lark.ConversationAttributesChanged:
		m, err := read[lark.Message[lark.ConversationData]](body)
		d := m.Data
		return chat(d.Conversation, d.ActorID, m.Timestamp, map[string]any{"member_count": len(d.MemberIDs)}), err
	case lark.ReportCreated, lark.ReportSettled:
		// Of the messages' senders it says how many they are, not who.
		m, err := read[lark.Message[lark.ReportData]](body)
		d := m.Data
		return chat(d.Conversation, d.ReporterID, m.Timestamp, map[string]any{
			"report_id": strconv.FormatInt(d.ReportID, 10), "kind": d.Kind, "message_count": d.MessageCount,
			"member_count": len(d.UserIDs), "outcome": string(d.Outcome),
		}), err
	case lark.MessageReactionAdded, lark.MessageReactionRemoved:
		return evdomain.Event{}, errNotTaken
	}
	return evdomain.Event{}, errUnknownType(typ)
}

// The subject is who posted, commented, reacted or reported, and of
// report.settled the author of what was reported.
func decodeMurmur(typ string, body []byte) (evdomain.Event, error) {
	switch murmur.Type(typ) {
	case murmur.PostCreated, murmur.PostDeleted:
		m, err := read[murmur.Message[murmur.PostData]](body)
		d := m.Data
		return event(d.AppID, d.AuthorID, m.Timestamp, map[string]any{
			"post_id": d.PostID, "visibility": d.Visibility, "attachment_count": len(d.Attachments), "deleted_by": string(d.DeletedBy),
		}), err
	case murmur.CommentCreated, murmur.CommentDeleted:
		m, err := read[murmur.Message[murmur.CommentData]](body)
		d := m.Data
		return event(d.AppID, d.AuthorID, m.Timestamp, map[string]any{
			"comment_id": d.CommentID, "post_id": d.PostID, "reply": d.ReplyTo != "", "deleted_by": string(d.DeletedBy),
		}), err
	case murmur.ReactionAdded:
		m, err := read[murmur.Message[murmur.ReactionData]](body)
		d := m.Data
		return event(d.AppID, d.UserID, m.Timestamp, map[string]any{"post_id": d.PostID, "reaction": d.Reaction}), err
	case murmur.ReportCreated:
		m, err := read[murmur.Message[murmur.ReportData]](body)
		d := m.Data
		return event(d.AppID, d.UserID, m.Timestamp, map[string]any{
			"case_id": d.CaseID, "post_id": d.PostID, "comment_id": d.CommentID, "kind": d.Kind,
		}), err
	case murmur.ReportSettled:
		m, err := read[murmur.Message[murmur.SettledData]](body)
		d := m.Data
		return event(d.AppID, d.AuthorID, m.Timestamp, map[string]any{
			"case_id": d.CaseID, "post_id": d.PostID, "comment_id": d.CommentID, "resolution": string(d.Resolution), "report_count": d.ReportCount,
		}), err
	}
	return evdomain.Event{}, errUnknownType(typ)
}

func read[M any](body []byte) (M, error) {
	var m M
	err := json.Unmarshal(body, &m)
	return m, err
}

func event(app, subject string, at time.Time, props map[string]any) evdomain.Event {
	return evdomain.Event{AppID: app, SubjectID: subject, OccurredAt: at, Properties: props}
}

func worth(amount int64, ev evdomain.Event) evdomain.Event {
	v := float64(amount)
	ev.Value = &v
	return ev
}

func chat(c lark.Conversation, subject string, at time.Time, props map[string]any) evdomain.Event {
	// A snowflake does not fit a JSON number.
	props["conversation_id"] = strconv.FormatInt(c.ConversationID, 10)
	props["conversation_type"] = string(c.ConversationType)
	return event(c.AppID, subject, at, props)
}
