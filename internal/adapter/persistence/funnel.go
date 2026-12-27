package persistence

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/luminyra/cask"
	appevents "github.com/luminyra/mast/internal/application/events"
	"github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/domain/fault"
)

// QueryFunnel counts raw events. Refuse a partial result once the archive
// may have taken any event the query needs, including a prior touch.
func (s *EventStore) QueryFunnel(ctx context.Context, app string, q appevents.Funnel) ([]appevents.FunnelStep, error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	start := q.StartTime
	withRegistration := slices.Contains(q.Steps, events.UserCreated)
	if withRegistration {
		start = start.Add(-30 * 24 * time.Hour)
	}
	steps, err := json.Marshal(q.Steps)
	if err != nil {
		return nil, err
	}
	var out []appevents.FunnelStep
	err = s.Snapshot(ctx, func(ctx context.Context) error {
		cutoff, err := s.progress(ctx, "archive")
		if err != nil {
			return err
		}
		if cutoff.After(start) {
			return fault.Precondition("the funnel needs events that have already reached the archive")
		}
		out, err = s.db.List[appevents.FunnelStep](ctx, funnelSQL, cask.Args{
			"app": app, "env": q.Env, "source": q.Source, "steps": string(steps),
			"start": start, "from": q.StartTime, "to": q.EndTime,
			"campaign": q.Campaign, "channel": q.Channel, "placement": q.Placement, "link": q.Link,
			"referral": q.Referral, "registration": withRegistration, "first": q.Attribution == "first",
		})
		return err
	})
	return out, err
}

// Select the first or last touch BEFORE filtering it by dimension, so one
// registration cannot be attributed to several links. Use occurrence time,
// not when the event or alias reached mast. Each pass of path keeps only the
// earliest occurrence after the previous step, once per person. Equal times
// cannot establish an order, even when step names repeat.
const funnelSQL = `
	WITH RECURSIVE steps AS (
		SELECT name, pos FROM jsonb_array_elements_text(@steps::jsonb) WITH ORDINALITY AS s(name,pos)
	), reported AS (
		SELECT e.event_id, e.name, e.occurred_at, ` + person + ` AS visitor,
			((@campaign = '' OR e.properties_json->>'campaign' = @campaign)
			AND (@channel = '' OR e.properties_json->>'channel' = @channel)
			AND (@placement = '' OR e.properties_json->>'placement' = @placement)
			AND (@link = '' OR e.properties_json->>'link' = @link)
			AND (@referral = '' OR coalesce(e.properties_json->>'referral','false') = @referral)) AS matches
		FROM events e ` + links + `
		WHERE e.app_id = @app AND e.env = @env AND e.source = @source
		  AND e.occurred_at >= @start AND e.occurred_at < @to
		  AND e.name <> 'ward.user.created'
		  AND (e.name IN (SELECT name FROM steps) OR (@registration AND e.name = 'redirect'))
		  AND gone.subject_id IS NULL AND v.anonymous_id IS NULL
	), attributed AS (
		SELECT DISTINCT ON (w.event_id) w.name, w.occurred_at, r.visitor, r.matches
		FROM events w JOIN reported r ON r.visitor = w.subject_id AND r.name = 'redirect'
			AND r.occurred_at <= w.occurred_at AND r.occurred_at > w.occurred_at - INTERVAL '720 hours'
		WHERE @registration AND w.app_id = @app AND w.env = @env
		  AND w.name = 'ward.user.created' AND w.source = 'platform:ward'
		  AND w.occurred_at >= @from AND w.occurred_at < @to
		ORDER BY w.event_id, CASE WHEN @first THEN r.occurred_at END ASC, r.occurred_at DESC, r.event_id
	), selected AS (
		SELECT name, occurred_at, visitor FROM reported
		WHERE matches AND occurred_at >= @from AND name IN (SELECT name FROM steps)
		UNION ALL
		SELECT name, occurred_at, visitor FROM attributed WHERE matches
	), totals AS (
		SELECT name, count(*) AS total, count(DISTINCT visitor) AS visitors FROM selected GROUP BY name
	), path AS (
		SELECT s.pos, e.visitor, min(e.occurred_at) AS at
		FROM steps s JOIN selected e ON s.name = e.name WHERE s.pos = 1 GROUP BY s.pos, e.visitor
		UNION ALL (
			SELECT DISTINCT ON (p.visitor) s.pos, p.visitor, e.occurred_at
			FROM path p JOIN steps s ON s.pos = p.pos + 1
			JOIN selected e ON e.name = s.name AND e.visitor = p.visitor AND e.occurred_at > p.at
			ORDER BY p.visitor, e.occurred_at
		)
	), reached AS (
		SELECT pos, count(*) AS n FROM path GROUP BY pos
	)
	SELECT s.name, coalesce(total,0) AS total, coalesce(visitors,0) AS visitors, coalesce(n,0) AS reached
	FROM steps s LEFT JOIN totals USING (name) LEFT JOIN reached USING (pos)
	ORDER BY s.pos`
