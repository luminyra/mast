//go:build integration

package persistence_test

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/mast/internal/adapter/archive"
	"github.com/luminyra/mast/internal/adapter/persistence"
	appevents "github.com/luminyra/mast/internal/application/events"
	appexp "github.com/luminyra/mast/internal/application/experiments"
	"github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/domain/experiments"
	"github.com/luminyra/mast/internal/testkit/memory"
)

// The archive takes everything that is old in one go, except what an
// experiment that has not ended is measured by. Ending it fixes its results,
// and lets the rest go.
func TestArchiveSparesExperiments(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	store := persistence.NewEventStore(db)
	dir := t.TempDir()
	svc := appevents.New(store, archive.Dir(dir), nil, nil, memory.IDs("ev"), nil)
	exps := appexp.New(persistence.NewExperimentStore(db), store, nil, nil, memory.IDs("exp"))

	now := time.Now().UTC()
	start := now.Add(-90 * 24 * time.Hour)
	exps.SetClock(func() time.Time { return start })
	exp, err := exps.Create(ctx, experiments.Experiment{
		AppID: app, Env: "prod", Name: "checkout", FlagKey: "checkout", ControlVariant: "a",
		ExpectedWeights:  []experiments.VariantWeight{{Variant: "a", Weight: 50}, {Variant: "b", Weight: 50}},
		PrimaryMetric:    experiments.MetricDefinition{Name: "paid", EventName: "paid", Kind: experiments.MetricConversion},
		GuardrailMetrics: []experiments.MetricDefinition{{Name: "refunds", EventName: "refunded", Kind: experiments.MetricConversion}},
	}, appexp.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := exps.Start(ctx, app, "prod", exp.ID, appexp.Actor{}); err != nil {
		t.Fatal(err)
	}
	exps.SetClock(func() time.Time { return now })

	var batch []events.Event
	add := func(env, name, subject string, props map[string]any, at time.Time) {
		batch = append(batch, events.Event{
			EventID: fmt.Sprintf("e%d", len(batch)), AppID: app, Env: env, Name: name, SubjectID: subject,
			Properties: props, OccurredAt: at, ReceivedAt: at,
		})
	}
	old := now.Add(-60 * 24 * time.Hour)
	for i := range 20 {
		who := fmt.Sprintf("u%d", i)
		add("prod", events.ExposureEventName, who, map[string]any{"flag": "checkout", "variant": string("ab"[i%2])}, old)
		add("prod", "paid", who, nil, old.Add(time.Minute))
		add("prod", "refunded", who, nil, old.Add(time.Minute))
	}
	needed := len(batch)
	for i := range 20 {
		who := fmt.Sprintf("u%d", i)
		add("prod", events.ExposureEventName, who, map[string]any{"flag": "other", "variant": "a"}, old)
		add("prod", "viewed", who, nil, old)
		add("dev", "paid", who, nil, old)
		add("prod", "paid", who, nil, start.Add(-time.Hour))
	}
	total := len(batch)
	add("prod", "viewed", "u1", nil, now)
	if _, err := store.InsertEvents(ctx, batch); err != nil {
		t.Fatal(err)
	}
	left := func() int {
		n, err := db.Get[int](ctx, `SELECT count(*) FROM events WHERE app_id = @app`, cask.Args{"app": app})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	results := func() string {
		t.Helper()
		res, err := exps.GetResults(ctx, app, "prod", exp.ID)
		if err != nil {
			t.Fatal(err)
		}
		if res.SRM.TotalExposures != 20 {
			t.Errorf("%d exposures counted, want 20", res.SRM.TotalExposures)
		}
		res.ComputedAt = time.Time{}
		b, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	rollUp(t, store)
	before := results()
	n, err := svc.ArchiveBefore(ctx, now.Add(-30*24*time.Hour), 7)
	if err != nil || n != total-needed || left() != needed+1 {
		t.Errorf("archived %d, %v and left %d; want %d and %d", n, err, left(), total-needed, needed+1)
	}
	if got := results(); got != before {
		t.Errorf("results changed with the archive:\n%s\n%s", before, got)
	}
	if _, err := exps.Conclude(ctx, app, "prod", exp.ID, "b", "", appexp.Actor{}); err != nil {
		t.Fatal(err)
	}
	if n, err := svc.ArchiveBefore(ctx, now.Add(-30*24*time.Hour), 7); err != nil || n != needed || left() != 1 {
		t.Errorf("archived %d, %v and left %d; want %d and 1", n, err, left(), needed)
	}
	if got := results(); got != before {
		t.Errorf("results changed once concluded:\n%s\n%s", before, got)
	}

	seen := map[string]int{}
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		f, err := os.Open(path) //nolint:gosec // A file of the test's own.
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		gz, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		for lines := bufio.NewScanner(gz); lines.Scan(); {
			var ev events.Event
			if err := json.Unmarshal(lines.Bytes(), &ev); err != nil {
				return err
			}
			if ev.AppID == app {
				seen[ev.EventID]++
			}
		}
		return nil
	})
	if err != nil || len(seen) != total {
		t.Errorf("the archive holds %d events, %v, want %d", len(seen), err, total)
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("%s was archived %d times", id, n)
		}
	}
}

// readObject returns the lines of an archive object.
func readObject(t *testing.T, objects appevents.Archive, key string) []string {
	t.Helper()
	body, err := objects.GetObject(t.Context(), key)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = body.Close() }()
	gz, err := gzip.NewReader(body)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for lines := bufio.NewScanner(gz); lines.Scan(); {
		out = append(out, lines.Text())
	}
	return out
}
