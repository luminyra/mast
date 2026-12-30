package events

import (
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	domain "github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/domain/fault"
	"github.com/luminyra/veto"
)

// The stages of an erasure, in order. It is over after EraseStored when
// there is no archive, and after EraseArchived otherwise.
const (
	StageWaiting  = "waiting"  // for EraseStored
	StageEvents   = "events"   // EraseStored goes through the app's events
	StageStored   = "stored"   // no more in PostgreSQL; waits for EraseArchived
	StageArchived = "archived" // EraseArchived goes through the app's archive
)

const (
	// eraseUsers is how many users of an app are erased in one go through its
	// events.
	eraseUsers = 50
	// defaultEraseBatch is how many events are looked at in one transaction.
	defaultEraseBatch = 1000
)

// ErasureStore keeps which users were deleted and how far their events are
// rid of them. All of it but ErasureApps and ErasureStatus is about one app.
type ErasureStore interface {
	// LockIdentities holds, until the transaction ends, that no user of the
	// app is deleted, or with deleting that nothing is stored of any.
	LockIdentities(ctx context.Context, appID string, deleting bool) error
	// ErasedIdentities returns those of users and of anonymousIDs that were
	// deleted, and up to when an event under the latter counts as late.
	ErasedIdentities(ctx context.Context, appID string, users, anonymousIDs []string) (erasedUsers map[string]bool, erasedVisitors map[string]time.Time, err error)
	// MixErased forgets the anonymous IDs under which nothing counts as late
	// any more, those of before late, and writes the rest anew, if any came
	// since the last time, so that the database does not tell when.
	MixErased(ctx context.Context, late time.Time) error
	// ErasedMixed returns when MixErased last ran, and NoteErasedMixed notes
	// it.
	ErasedMixed(ctx context.Context) (time.Time, error)
	NoteErasedMixed(ctx context.Context, at time.Time) error
	// StartErasure notes that e's user is deleted and takes their aliases. It
	// reports false when an erasure of the same user is under way.
	StartErasure(ctx context.Context, e domain.Erasure) (bool, error)
	HasEvent(ctx context.Context, appID, eventID string) (bool, error)

	// ErasureApps returns the apps with erasures at one of stages.
	ErasureApps(ctx context.Context, stages ...string) ([]string, error)
	ErasureStatus(ctx context.Context, appID string) ([]ErasureCount, error)
	// SubjectRecords returns what is stored of each of subjects, or of every
	// subject when there are none, in the order of their IDs.
	SubjectRecords(ctx context.Context, appID string, subjects []string) ([]SubjectRecord, error)

	// StartScan moves up to limit erasures from one stage to the next, whose
	// scan starts, and returns how many. There is one scan of a stage at once.
	StartScan(ctx context.Context, appID, from, to string, limit int) (int, error)
	// LockScan returns how far the scan of a stage is, if there is one, and
	// holds it until the transaction ends.
	LockScan(ctx context.Context, appID, stage string) (Scan, bool, error)
	MoveScan(ctx context.Context, appID, stage string, to Scan) error
	// EndScan moves the erasures of a scan to the next stage, or deletes them
	// when that is empty.
	EndScan(ctx context.Context, appID, stage, next string) error
	Erasures(ctx context.Context, appID, stage string) ([]domain.Erasure, []domain.ErasedVisitor, error)
	// AddOwnVisitors adds to the erasures at a stage the anonymous IDs that
	// were never linked, but are in stored events of the user and of nobody
	// else.
	AddOwnVisitors(ctx context.Context, appID, stage string) error

	// PurgeErased deletes what waits to be sent about the users, and the
	// records of their events that were not taken. In what waits about others
	// it strikes them out.
	PurgeErased(ctx context.Context, appID string, erasures []domain.Erasure, visitors []domain.ErasedVisitor) error
	// MeasuredComings returns which events of users who came or went are
	// measured by an experiment that is under way.
	MeasuredComings(ctx context.Context, appID string) ([]domain.Measured, error)
	// EraseEvents puts what x returns in place of the next limit events after
	// the ID after, and returns the last ID, empty when there are none.
	EraseEvents(ctx context.Context, appID, after string, limit int, x *domain.Eraser) (last string, err error)

	// ArchiveErased returns when the app's archive was last gone through, and
	// NoteArchiveErased notes it.
	ArchiveErased(ctx context.Context, appID string) (time.Time, error)
	NoteArchiveErased(ctx context.Context, appID string, at time.Time) error
}

// Scan is how far a scan got: the last event or object that it is through
// with, and how many objects it had to leave as they are.
type Scan struct {
	Position string
	Failed   int
}

// ErasureCount is how many erasures are at a stage, and since when the first
// of them.
type ErasureCount struct {
	Stage  string
	Count  int
	Oldest time.Time
}

// SubjectRecord is how much is stored under the ID of a subject.
type SubjectRecord struct {
	ID string
	// Events are those with the ID, without those of anonymous IDs.
	Events int
	// AnonymousIDs are those linked to the subject.
	AnonymousIDs int
}

// isUser reports whether a subject's ID can be a user's.
func isUser(id string) bool {
	return id != "" && !slices.ContainsFunc([]string{domain.AnonymousPrefix, domain.ErasedPrefix, "system:"}, func(p string) bool { return strings.HasPrefix(id, p) })
}

// DeleteUser is the command input for platform-triggered user deletion.
type DeleteUser struct {
	AppID     string
	SubjectID string
	Told      domain.Event
}

// Validate checks app_id and user_id before opening a transaction.
func (c DeleteUser) Validate() error { return validateErase(c.AppID, c.SubjectID) }

type deleteUserHandler struct{ s *Service }

func (h deleteUserHandler) Handle(ctx context.Context, c DeleteUser) (bool, error) {
	told := c.Told
	return h.s.eraseInTx(ctx, c.AppID, c.SubjectID, Actor{Kind: "service", ID: strings.TrimPrefix(told.Source, domain.PlatformSource)}, &told)
}

// DeleteUser deletes subjectID, of whom told says at the platform that they
// were deleted. From when it returns, nothing about them is stored any more;
// what is stored goes with EraseStored and EraseArchived. told itself is kept
// without them. It reports false when they were deleted before.
func (s *Service) DeleteUser(ctx context.Context, appID, subjectID string, told domain.Event) (bool, error) {
	return s.commands().deleteUser.Handle(ctx, DeleteUser{AppID: appID, SubjectID: subjectID, Told: told})
}

// EraseUser is the command input for operator-initiated user erasure.
type EraseUser struct {
	AppID     string
	SubjectID string
}

// Validate checks app_id and user_id before opening a transaction.
func (c EraseUser) Validate() error { return validateErase(c.AppID, c.SubjectID) }

type eraseUserHandler struct{ s *Service }

func (h eraseUserHandler) Handle(ctx context.Context, c EraseUser) (bool, error) {
	return h.s.eraseInTx(ctx, c.AppID, c.SubjectID, Actor{Kind: "system", ID: "operator"}, nil)
}

// EraseUser is DeleteUser for an operator, whom nothing told. It also goes
// through everything again for a user who was deleted before. It reports false
// when that is still under way.
func (s *Service) EraseUser(ctx context.Context, appID, subjectID string) (bool, error) {
	return s.commands().eraseUser.Handle(ctx, EraseUser{AppID: appID, SubjectID: subjectID})
}

func validateErase(appID, subjectID string) error {
	if err := veto.All(veto.Field("app_id", appID, veto.Required), veto.Field("user_id", subjectID, veto.Required)); err != nil {
		return fault.Invalid(err.Error(), err)
	}
	if strings.ContainsRune(appID+subjectID, 0) {
		return fault.Invalid("identifiers must not contain NUL characters", nil)
	}
	if !isUser(subjectID) {
		return fault.Invalid(fmt.Sprintf("user_id must be a user, and none has an ID such as %q", subjectID), nil)
	}
	return nil
}

func (s *Service) eraseInTx(ctx context.Context, appID, subjectID string, by Actor, told *domain.Event) (bool, error) {
	if err := s.store.LockIdentities(ctx, appID, true); err != nil {
		return false, err
	}
	if told != nil {
		gone, _, err := s.store.ErasedIdentities(ctx, appID, []string{subjectID}, nil)
		if err != nil || len(gone) > 0 {
			return false, err
		}
	}
	// Taken with the lock, so everything stored of the user came before.
	now := s.now()
	erasure := domain.NewErasure(appID, subjectID, now)
	ok, err := s.store.StartErasure(ctx, erasure)
	if err != nil || !ok {
		return false, err
	}
	if told != nil {
		if err := s.keepTold(ctx, *told, erasure, now); err != nil {
			return false, err
		}
	}
	if s.audit == nil {
		return true, nil
	}
	// Not whom: the audit log keeps what it has.
	if err := s.audit.Record(ctx, AuditEvent{
		App: appID, ActorKind: by.Kind, ActorID: by.ID, Action: "user.erase", Resource: "erasure", ResourceID: erasure.ID, Outcome: "success",
	}); err != nil {
		return false, err
	}
	return true, nil
}

// keepTold stores the event that told of the deletion, without the user,
// unless an older mast stored it before. One that cannot be stored is left
// out: the user is deleted all the same.
func (s *Service) keepTold(ctx context.Context, ev domain.Event, erasure domain.Erasure, now time.Time) error {
	ev.AppID, ev.SubjectID = erasure.AppID, erasure.SubjectID
	ev.ReceivedAt, ev.OccurredAt = now, domain.NormalizeTimestamp(ev.OccurredAt, time.Time{}, now)
	ev.Redact()
	storable := func(ev domain.Event) bool { return ev.Validate() == nil }
	if storable(ev) { // or an older mast did not store it either
		if known, err := s.store.HasEvent(ctx, ev.AppID, ev.EventID); err != nil || known {
			return err
		}
	}
	measured, err := s.store.MeasuredComings(ctx, ev.AppID)
	if err != nil {
		return err
	}
	x := domain.NewEraser([]domain.Erasure{erasure}, nil)
	x.Keep(measured)
	ev, _ = x.Erase(ev)
	if !storable(ev) {
		return nil
	}
	inserted, err := s.store.InsertEvents(ctx, []domain.Event{ev})
	if err != nil || len(inserted) == 0 || s.publisher == nil {
		return err
	}
	return s.publisher.PublishEventsIngested(ctx, ingestedData(inserted))
}

// EraseStored is the command input for scrubbing deleted users from stored events.
type EraseStored struct {
	Budget time.Duration
}

type eraseStoredHandler struct{ s *Service }

func (h eraseStoredHandler) Handle(ctx context.Context, c EraseStored) (int, error) {
	return h.s.eraseStored(ctx, c.Budget)
}

// EraseStored takes deleted users out of PostgreSQL, a batch of events in a
// transaction, for as long as budget or until nothing is left to do. The next
// call goes on where this one ended, and does one batch at least. Several may
// run at once. An app that fails is left for the next call, and does not hold up
// the others. It returns how many users it finished with.
func (s *Service) EraseStored(ctx context.Context, budget time.Duration) (int, error) {
	return s.commands().eraseStored.Handle(ctx, EraseStored{Budget: budget})
}

func (s *Service) eraseStored(ctx context.Context, budget time.Duration) (int, error) {
	started, done := time.Now(), 0
	failed := map[string]bool{}
	var left []error
	for {
		apps, err := s.store.ErasureApps(ctx, StageWaiting, StageEvents)
		if err != nil {
			return done, errors.Join(append(left, err)...)
		}
		apps = slices.DeleteFunc(apps, func(app string) bool { return failed[app] })
		if len(apps) == 0 {
			return done, errors.Join(left...)
		}
		for _, app := range apps {
			for more := true; more; {
				var n int
				n, more, err = s.eraseStep(ctx, app)
				if ctx.Err() != nil && err != nil {
					return done, err
				}
				if err != nil {
					failed[app], more = true, false
					left = append(left, fmt.Errorf("deleted users of %s are still in its stored events: %w", app, err))
				} else {
					done += n
				}
				if time.Since(started) > budget {
					return done, errors.Join(left...)
				}
			}
		}
	}
}

// eraseStep does one transaction's worth of an app's scan. It returns how
// many users that finished, and whether the scan goes on.
func (s *Service) eraseStep(ctx context.Context, app string) (done int, more bool, err error) {
	err = s.store.Tx(ctx, func(ctx context.Context) error {
		done, more = 0, false
		scan, scanning, err := s.store.LockScan(ctx, app, StageEvents)
		if err != nil {
			return err
		}
		if !scanning {
			if _, err := s.store.StartScan(ctx, app, StageWaiting, StageEvents, eraseUsers); err != nil {
				return err
			}
			if err := s.store.AddOwnVisitors(ctx, app, StageEvents); err != nil {
				return err
			}
		}
		erasures, visitors, err := s.store.Erasures(ctx, app, StageEvents)
		if err != nil || len(erasures) == 0 {
			if scanning && err == nil {
				err = s.store.EndScan(ctx, app, StageEvents, "")
			}
			return err
		}
		if !scanning {
			more = true
			return s.store.PurgeErased(ctx, app, erasures, visitors)
		}
		measured, err := s.store.MeasuredComings(ctx, app)
		if err != nil {
			return err
		}
		x := domain.NewEraser(erasures, visitors)
		x.Keep(measured)
		last, err := s.store.EraseEvents(ctx, app, scan.Position, cmp.Or(s.EraseBatch, defaultEraseBatch), x)
		if err != nil {
			return err
		}
		if last != "" {
			more = true
			return s.store.MoveScan(ctx, app, StageEvents, Scan{Position: last})
		}
		done = len(erasures)
		next := StageStored
		if s.archive == nil {
			next = ""
		}
		return s.store.EndScan(ctx, app, StageEvents, next)
	})
	return done, more, err
}

// EraseArchived is the command input for scrubbing deleted users from archived objects.
type EraseArchived struct {
	Every  time.Duration
	Budget time.Duration
}

type eraseArchivedHandler struct{ s *Service }

func (h eraseArchivedHandler) Handle(ctx context.Context, c EraseArchived) (int, error) {
	return h.s.eraseArchived(ctx, c.Every, c.Budget)
}

// EraseArchived takes the users that EraseStored is through with out of the
// archive. That reads all of an app's archive, so it starts only when the last
// time was every ago, for all users deleted since. It ends after budget and
// goes on with the next call. An object that it cannot read or write is left
// and told to Unreadable; the users then stay for the next time, and it
// returns an error once it is through with the others. So it does when an app
// fails as a whole.
// It must not run beside itself or ArchiveBefore. It returns how many users it
// finished with.
func (s *Service) EraseArchived(ctx context.Context, every, budget time.Duration) (int, error) {
	return s.commands().eraseArchived.Handle(ctx, EraseArchived{Every: every, Budget: budget})
}

func (s *Service) eraseArchived(ctx context.Context, every, budget time.Duration) (int, error) {
	if s.archive == nil {
		return 0, nil
	}
	apps, err := s.store.ErasureApps(ctx, StageStored, StageArchived)
	if err != nil {
		return 0, err
	}
	started, done := time.Now(), 0
	over := func() bool { return time.Since(started) > budget }
	var left []error
	for _, app := range apps {
		n, more, err := s.eraseArchiveOf(ctx, app, every, over)
		done += n
		if err != nil {
			if ctx.Err() != nil {
				return done, err
			}
			left = append(left, err)
			more = over()
		}
		if more {
			break
		}
	}
	return done, errors.Join(left...)
}

// eraseArchiveOf is EraseArchived for one app, until over says that the time is
// up. It returns how many users that finished, and whether the time was up.
func (s *Service) eraseArchiveOf(ctx context.Context, app string, every time.Duration, over func() bool) (done int, more bool, err error) {
	scan, scanning, err := s.archiveScan(ctx, app, every)
	if err != nil || !scanning {
		return 0, false, err
	}
	erasures, visitors, err := s.store.Erasures(ctx, app, StageArchived)
	if err != nil {
		return 0, false, err
	}
	x := domain.NewEraser(erasures, visitors)
	for key, err := range s.archive.ListObjects(ctx, "events/"+app+"/", scan.Position) {
		if err != nil {
			return 0, false, err
		}
		if !strings.HasSuffix(key, archiveSuffix) {
			continue // not of mast
		}
		if err := s.eraseObject(ctx, key, x); err != nil {
			if ctx.Err() != nil {
				return 0, false, err
			}
			scan.Failed++
			if s.Unreadable != nil {
				s.Unreadable(ctx, key, err)
			}
		}
		scan.Position = key
		if err := s.store.MoveScan(ctx, app, StageArchived, scan); err != nil {
			return 0, false, err
		}
		if over() {
			return 0, true, nil
		}
	}
	if scan.Failed > 0 {
		return 0, false, errors.Join(s.store.EndScan(ctx, app, StageArchived, StageStored),
			fmt.Errorf("deleted users of %s may still be in %d objects of the archive that could not be read or written", app, scan.Failed))
	}
	if err := s.store.EndScan(ctx, app, StageArchived, ""); err != nil {
		return 0, false, err
	}
	return len(erasures), false, nil
}

// ForgetErased is the command input for mixing and forgetting old erased IDs.
type ForgetErased struct{}

type forgetErasedHandler struct{ s *Service }

func (h forgetErasedHandler) Handle(ctx context.Context, _ ForgetErased) (struct{}, error) {
	now := h.s.now()
	last, err := h.s.store.ErasedMixed(ctx)
	if err != nil || last.After(now.Add(-time.Hour)) {
		return struct{}{}, err
	}
	// No event is taken to have occurred longer ago.
	if err := h.s.store.MixErased(ctx, now.Add(-domain.MaxClockPastAge)); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, h.s.store.NoteErasedMixed(ctx, now)
}

// ForgetErased keeps what is kept of deleted IDs from telling more than that
// they were deleted. It does so once an hour at most.
func (s *Service) ForgetErased(ctx context.Context) error {
	_, err := s.commands().forgetErased.Handle(ctx, ForgetErased{})
	return err
}

// archiveScan returns how far the scan of app's archive is that is under
// way, or starts one when the last began every ago.
func (s *Service) archiveScan(ctx context.Context, app string, every time.Duration) (scan Scan, ok bool, err error) {
	err = s.store.Tx(ctx, func(ctx context.Context) error {
		if scan, ok, err = s.store.LockScan(ctx, app, StageArchived); err != nil || ok {
			return err
		}
		last, err := s.store.ArchiveErased(ctx, app)
		if err != nil || last.After(s.now().Add(-every)) {
			return err
		}
		n, err := s.store.StartScan(ctx, app, StageStored, StageArchived, 1000)
		if ok = n > 0; err != nil || !ok {
			return err
		}
		return s.store.NoteArchiveErased(ctx, app, s.now())
	})
	return scan, ok, err
}

// eraseObject writes the archive object at key anew without the users of x,
// if it has any.
func (s *Service) eraseObject(ctx context.Context, key string, x *domain.Eraser) error {
	body, err := s.archive.GetObject(ctx, key)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	in, err := gzip.NewReader(body)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	out := gzip.NewWriter(&buf)
	changed := false
	for lines := bufio.NewReader(in); ; {
		line, err := lines.ReadBytes('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if len(bytes.TrimSpace(line)) > 0 {
			erased, ok, err := eraseLine(line, x)
			if err != nil {
				return err
			}
			changed = changed || ok
			if _, err := out.Write(erased); err != nil {
				return err
			}
		}
		if err != nil {
			break
		}
	}
	if !changed {
		return nil
	}
	if err := out.Close(); err != nil {
		return err
	}
	return s.archive.PutObject(ctx, key, archiveType, &buf, int64(buf.Len()))
}

// eraseLine returns the event of line without the users of x, or line itself
// when it has none of them.
func eraseLine(line []byte, x *domain.Eraser) ([]byte, bool, error) {
	var ev domain.Event
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.UseNumber() // a number stays as it was written
	if err := dec.Decode(&ev); err != nil {
		return nil, false, err
	}
	ev, changed := x.Erase(ev)
	if !changed {
		return line, false, nil
	}
	b, err := json.Marshal(ev)
	return append(b, '\n'), true, err
}
