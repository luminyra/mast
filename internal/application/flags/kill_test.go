package flags_test

import (
	"testing"
	"time"

	appflags "github.com/luminyra/mast/internal/application/flags"
	domain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/mast/internal/testkit/memory"
	"github.com/luminyra/vane"
)

// env drives one environment, each step made from what is current.
type env struct {
	*testing.T
	svc *appflags.Service
}

func newEnv(t *testing.T) env {
	return env{t, appflags.New(memory.NewFlags(), nil, nil, nil)}
}

func (e env) made(rel domain.Release, err error) domain.Release {
	e.Helper()
	if err != nil {
		e.Fatal(err)
	}
	return rel
}

func (e env) live() domain.Release {
	e.Helper()
	return e.made(e.svc.GetRelease(e.Context(), "shop", "prod", 0))
}

func (e env) publish(doc string) domain.Release {
	e.Helper()
	return e.made(e.svc.PublishRelease(e.Context(), "shop", "prod", appflags.Publication{DocumentJSON: doc, BaseVersion: e.live().Version}, appflags.Actor{}))
}

// kill throws the kill switch of pay, or restores it.
func (e env) kill(killed bool) domain.Release {
	e.Helper()
	return e.made(e.svc.KillFlag(e.Context(), "shop", "prod", "pay", killed, "", appflags.Actor{}))
}

func (e env) rollback(version int64) domain.Release {
	e.Helper()
	return e.made(e.svc.RollbackRelease(e.Context(), "shop", "prod", version, "", appflags.Actor{}))
}

// want checks whether pay is killed in the latest release, for a backend
// that waits for it, in an evaluation and in a client's snapshot.
func (e env) want(when string, killed bool) {
	e.Helper()
	rel, changed, err := e.svc.PollRelease(e.Context(), "shop", "prod", e.live().Version-1, time.Second, nil)
	if err != nil || !changed || rel.Document.Flags["pay"].Killed != killed {
		e.Errorf("%s: a backend gets %s, %v, want killed = %v", when, rel.RawJSON, err, killed)
	}
	ev, err := e.svc.Evaluate(e.Context(), "shop", "prod", "pay", vane.Context{Subject: "u"}, false)
	if err != nil || (ev.Evaluation.Reason == vane.ReasonKilled) != killed {
		e.Errorf("%s: evaluated %+v, %v, want killed = %v", when, ev, err, killed)
	}
	snap, err := e.svc.Snapshot(e.Context(), "shop", "prod", vane.Context{Subject: "u"})
	if _, served := snap.Flags["pay"]; err != nil || served == killed {
		e.Errorf("%s: served to clients = %v, %v, want %v", when, served, err, !killed)
	}
}

const (
	payOff    = `{"flags":{"pay":{"default":"off"}}}`
	payOn     = `{"flags":{"pay":{"default":"on"},"banner":{"default":"on"}}}`
	payKilled = `{"flags":{"pay":{"default":"on","killed":true}}}`
	noPay     = `{"flags":{"banner":{"default":"off"}}}`
)

// A rollback takes back everything but a kill switch, and a restored flag
// serves as the release that is live by then has it.
func TestRollbackKeepsKillSwitches(t *testing.T) {
	e := newEnv(t)
	first := e.publish(payOff)
	e.publish(payOn)
	e.kill(true)

	rel := e.rollback(1)
	e.want("rolled back to a release with the flag live", true)
	if rel.SHA256 == first.SHA256 || len(rel.Document.Flags) != 1 || rel.Document.Flags["pay"].Default != "off" {
		t.Errorf("rolled back to %s, want v1 with pay killed and a hash of its own", rel.RawJSON)
	}
	if e.rollback(3); e.live().Document.Flags["pay"].Default != "on" {
		t.Errorf("rolled back to %s, want v3", e.live().RawJSON)
	}
	e.want("rolled back to a release with the flag killed", true)

	e.rollback(1)
	if restored := e.kill(false); restored.SHA256 != first.SHA256 {
		t.Errorf("restored to %s, want the rules of v1, which is live", restored.RawJSON)
	}
	e.want("restored", false)
	if rel := e.rollback(2); rel.Document.Flags["pay"].Default != "on" {
		t.Errorf("rolled back to %s, want v2", rel.RawJSON)
	}
	e.want("rolled back once restored", false)
	e.rollback(3)
	e.want("rolled back to a release with the flag killed, once restored", true)
}

// Removing a killed flag does not take its kill switch back either: it is
// there again as soon as the flag is.
func TestKillSwitchesOutliveTheFlag(t *testing.T) {
	for name, remove := range map[string]func(e env){
		"rollback": func(e env) { e.rollback(1) },
		"publish":  func(e env) { e.publish(noPay) },
	} {
		for how, bring := range map[string]func(e env){
			"rollback": func(e env) { e.rollback(2) },
			"publish":  func(e env) { e.publish(payOn) },
		} {
			t.Run("removed by "+name+", back by "+how, func(t *testing.T) {
				e := newEnv(t)
				e.publish(noPay)
				e.publish(payOn)
				e.kill(true)
				remove(e)
				if _, ok := e.live().Document.Flags["pay"]; ok {
					t.Fatal("pay is still there")
				}
				e.publish(noPay) // however long ago
				bring(e)
				e.want("brought back", true)
				e.kill(false)
				e.want("restored", false)
				// Restored, removing and adding it is as with any flag.
				e.publish(noPay)
				bring(e)
				e.want("brought back once restored", false)
			})
		}
	}
}

// Neither saving a draft nor publishing takes a kill switch back.
func TestPublishingKeepsKillSwitches(t *testing.T) {
	e := newEnv(t)
	e.publish(payOff)
	e.kill(true)
	e.publish(payOn)
	e.want("published a document", true)
	if e.live().Document.Flags["pay"].Default != "on" || e.live().Document.Flags["banner"].Killed {
		t.Errorf("live = %s, want the document published but for the switch", e.live().RawJSON)
	}
	draft, err := e.svc.PutDraft(t.Context(), "shop", "prod", payOff, e.live().Version, 0, appflags.Actor{})
	if err != nil || !draft.Document.Flags["pay"].Killed {
		t.Fatalf("draft = %s, %v, want pay killed in it", draft.RawJSON, err)
	}
	e.made(e.svc.PublishRelease(t.Context(), "shop", "prod", appflags.Publication{BaseVersion: draft.BaseVersion, DraftRevision: draft.Revision}, appflags.Actor{}))
	e.want("published the draft", true)

	// A document may throw one, which only restoring takes back.
	e.kill(false)
	e.publish(payKilled)
	e.publish(payOn)
	e.want("published over a kill switch that was published", true)
}
