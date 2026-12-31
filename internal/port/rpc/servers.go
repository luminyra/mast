package rpc

import (
	"cmp"
	"context"
	"encoding/json"
	"time"

	mastv1 "github.com/luminyra/mast/api/gen/go/mast/v1"
	appevents "github.com/luminyra/mast/internal/application/events"
	appexp "github.com/luminyra/mast/internal/application/experiments"
	appflags "github.com/luminyra/mast/internal/application/flags"
	evdomain "github.com/luminyra/mast/internal/domain/events"
	expdomain "github.com/luminyra/mast/internal/domain/experiments"
	flagdomain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/vane"
	"github.com/luminyra/wake"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Flags implements mastv1.FlagServiceServer.
type Flags struct {
	mastv1.UnimplementedFlagServiceServer
	Service *appflags.Service
	Auth    *Auth
}

func (s *Flags) GetDraft(ctx context.Context, r *mastv1.GetDraftRequest) (*mastv1.Draft, error) {
	if _, err := s.Auth.Require(ctx, r.GetAppId()); err != nil {
		return nil, err
	}
	d, err := s.Service.GetDraft(ctx, r.GetAppId(), r.GetEnv())
	if err != nil {
		return nil, err
	}
	return draftToPB(d), nil
}

func (s *Flags) PutDraft(ctx context.Context, r *mastv1.PutDraftRequest) (*mastv1.Draft, error) {
	who, err := s.Auth.Require(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	d, err := s.Service.PutDraft(ctx, r.GetAppId(), r.GetEnv(), r.GetDocumentJson(), r.GetExpectedBaseVersion(), r.GetExpectedRevision(), who.Actor)
	if err != nil {
		return nil, err
	}
	return draftToPB(d), nil
}

func (s *Flags) DiscardDraft(ctx context.Context, r *mastv1.DiscardDraftRequest) (*mastv1.DiscardDraftResponse, error) {
	who, err := s.Auth.Require(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	ok, err := s.Service.DiscardDraft(ctx, r.GetAppId(), r.GetEnv(), r.GetExpectedRevision(), who.Actor)
	if err != nil {
		return nil, err
	}
	return &mastv1.DiscardDraftResponse{Discarded: ok}, nil
}

func (s *Flags) DiffDraft(ctx context.Context, r *mastv1.DiffDraftRequest) (*mastv1.DiffDraftResponse, error) {
	if _, err := s.Auth.Require(ctx, r.GetAppId()); err != nil {
		return nil, err
	}
	base, changes, err := s.Service.DiffDraft(ctx, r.GetAppId(), r.GetEnv())
	if err != nil {
		return nil, err
	}
	out := &mastv1.DiffDraftResponse{BaseVersion: base}
	for _, c := range changes {
		out.Changes = append(out.Changes, &mastv1.FlagChange{
			Key:     c.Key,
			Kind:    changeKindToPB(c.Kind),
			OldJson: c.OldJSON,
			NewJson: c.NewJSON,
		})
	}
	return out, nil
}

func (s *Flags) PublishRelease(ctx context.Context, r *mastv1.PublishReleaseRequest) (*mastv1.Release, error) {
	who, err := s.Auth.Require(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	rel, err := s.Service.PublishRelease(ctx, r.GetAppId(), r.GetEnv(), appflags.Publication{
		Comment:       r.GetComment(),
		DocumentJSON:  r.GetDocumentJson(),
		BaseVersion:   r.GetExpectedBaseVersion(),
		DraftRevision: r.GetExpectedDraftRevision(),
	}, who.Actor)
	if err != nil {
		return nil, err
	}
	return releaseToPB(rel), nil
}

func (s *Flags) RollbackRelease(ctx context.Context, r *mastv1.RollbackReleaseRequest) (*mastv1.Release, error) {
	who, err := s.Auth.Require(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	rel, err := s.Service.RollbackRelease(ctx, r.GetAppId(), r.GetEnv(), r.GetTargetVersion(), r.GetOverUnreadableVersion(), r.GetExpectedBaseVersion(), r.GetComment(), who.Actor)
	if err != nil {
		return nil, err
	}
	return releaseToPB(rel), nil
}

func (s *Flags) KillFlag(ctx context.Context, r *mastv1.KillFlagRequest) (*mastv1.Release, error) {
	who, err := s.Auth.Require(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	rel, err := s.Service.KillFlag(ctx, r.GetAppId(), r.GetEnv(), r.GetFlagKey(), r.GetKilled(), r.GetComment(), who.Actor)
	if err != nil {
		return nil, err
	}
	return releaseToPB(rel), nil
}

func (s *Flags) GetRelease(ctx context.Context, r *mastv1.GetReleaseRequest) (*mastv1.Release, error) {
	if _, err := s.Auth.Require(ctx, r.GetAppId()); err != nil {
		return nil, err
	}
	rel, err := s.Service.GetRelease(ctx, r.GetAppId(), r.GetEnv(), r.GetVersion())
	if err != nil {
		return nil, err
	}
	return releaseToPB(rel), nil
}

func (s *Flags) ListReleases(ctx context.Context, r *mastv1.ListReleasesRequest) (*mastv1.ListReleasesResponse, error) {
	if _, err := s.Auth.Require(ctx, r.GetAppId()); err != nil {
		return nil, err
	}
	list, next, err := s.Service.ListReleases(ctx, r.GetAppId(), r.GetEnv(), r.GetPageToken(), int(r.GetLimit()))
	if err != nil {
		return nil, err
	}
	out := &mastv1.ListReleasesResponse{NextPageToken: next}
	for _, rel := range list {
		out.Releases = append(out.Releases, releaseToPB(rel))
	}
	return out, nil
}

func (s *Flags) Evaluate(ctx context.Context, r *mastv1.EvaluateRequest) (*mastv1.EvaluateResponse, error) {
	who, err := s.Auth.Require(ctx, r.GetAppId(), r.GetEnv())
	if err != nil {
		return nil, err
	}
	if (r.GetUseDraft() || r.GetDocumentJson() != "") && who.ReadKey {
		return nil, errReadOnly // a draft is not published yet
	}
	res, err := s.Service.Evaluate(ctx, r.GetAppId(), r.GetEnv(), r.GetFlagKey(), callerFromPB(r.GetCaller()), r.GetUseDraft(), r.GetDocumentJson())
	if err != nil {
		return nil, err
	}
	return &mastv1.EvaluateResponse{
		Key:            res.Evaluation.Key,
		ValueJson:      res.ValueJSON,
		Variant:        res.Evaluation.Variant,
		Reason:         res.Evaluation.Reason.String(),
		Rule:           res.Evaluation.Rule,
		Bucket:         int32(min(max(res.Evaluation.Bucket, -1), 1<<30)), //nolint:gosec // Bounded.
		ReleaseVersion: res.ReleaseVersion,
	}, nil
}

func (s *Flags) Snapshot(ctx context.Context, r *mastv1.SnapshotRequest) (*mastv1.SnapshotResponse, error) {
	who, err := s.Auth.Require(ctx, r.GetAppId(), r.GetEnv())
	if err != nil {
		return nil, err
	}
	caller := callerFromPB(r.GetCaller())
	if who.Own != nil {
		if caller, err = ownContext(*who.Own, r.GetAppId(), r.GetCaller()); err != nil {
			return nil, err
		}
	}
	res, err := s.Service.Snapshot(ctx, r.GetAppId(), r.GetEnv(), caller)
	if err != nil {
		return nil, err
	}
	out := &mastv1.SnapshotResponse{
		ReleaseVersion: res.ReleaseVersion,
		Etag:           res.ETag,
		Flags:          make(map[string]*mastv1.SnapshotFlag, len(res.Flags)),
	}
	for k, cf := range res.Flags {
		b, err := json.Marshal(cf.Value)
		if err != nil {
			return nil, err
		}
		out.Flags[k] = &mastv1.SnapshotFlag{ValueJson: string(b), Variant: cf.Variant}
	}
	return out, nil
}

func (s *Flags) PollRelease(ctx context.Context, r *mastv1.PollReleaseRequest) (*mastv1.PollReleaseResponse, error) {
	// Of an app that is off, only kills are told, to those that know what these
	// are. The others are refused, and try again later.
	may := func(who Grant, err error) (bool, error) {
		if err == nil && who.AppOff && !r.GetTakesKills() {
			err = errAppDisabled
		}
		return !who.AppOff, err
	}
	if _, err := may(s.Auth.Require(ctx, r.GetAppId(), r.GetEnv())); err != nil {
		return nil, err
	}
	got, err := s.Service.PollRelease(ctx, r.GetAppId(), r.GetEnv(), appflags.Poll{
		Since: r.GetSinceVersion(), Killed: r.GetKilledFlags(), TakesKills: r.GetTakesKills(), Wait: time.Duration(r.GetWaitSeconds()) * time.Second,
		Allowed: func() (bool, error) {
			return may(s.Auth.Still(ctx, r.GetAppId(), r.GetEnv()))
		},
	})
	if err != nil {
		return nil, err
	}
	resp := &mastv1.PollReleaseResponse{Changed: got.Changed, AppDisabled: got.Off, KilledFlags: got.Killed}
	if got.Changed {
		resp.Release = releaseToPB(got.Release)
	}
	return resp, nil
}

func (s *Flags) ReportInstance(ctx context.Context, r *mastv1.ReportInstanceRequest) (*mastv1.InstanceStatus, error) {
	if _, err := s.Auth.Require(ctx, r.GetAppId(), r.GetEnv()); err != nil {
		return nil, err
	}
	st, err := s.Service.ReportInstance(ctx, flagdomain.InstanceStatus{
		AppID:           r.GetAppId(),
		Env:             r.GetEnv(),
		InstanceID:      r.GetInstanceId(),
		Service:         r.GetService(),
		AppliedVersion:  r.GetAppliedVersion(),
		RejectedVersion: r.GetRejectedVersion(),
		RejectReason:    r.GetRejectReason(),
		SDKVersion:      r.GetSdkVersion(),
		TakesKills:      r.GetTakesKills(),
	})
	if err != nil {
		return nil, err
	}
	return instanceToPB(st), nil
}

func (s *Flags) ListInstances(ctx context.Context, r *mastv1.ListInstancesRequest) (*mastv1.ListInstancesResponse, error) {
	if _, err := s.Auth.Require(ctx, r.GetAppId()); err != nil {
		return nil, err
	}
	list, err := s.Service.ListInstances(ctx, r.GetAppId(), r.GetEnv())
	if err != nil {
		return nil, err
	}
	out := &mastv1.ListInstancesResponse{}
	for _, st := range list {
		out.Instances = append(out.Instances, instanceToPB(st))
	}
	return out, nil
}

func (s *Flags) ListAudit(ctx context.Context, r *mastv1.ListAuditRequest) (*mastv1.ListAuditResponse, error) {
	if _, err := s.Auth.Require(ctx, r.GetAppId()); err != nil {
		return nil, err
	}
	page, err := s.Service.ListAudit(ctx, r.GetAppId(), wake.Query{
		Action:       r.GetAction(),
		ResourceType: r.GetResourceType(),
		Limit:        int(r.GetPageSize()),
		Cursor:       r.GetPageToken(),
	})
	if err != nil {
		return nil, err
	}
	out := &mastv1.ListAuditResponse{NextPageToken: page.Next}
	for _, e := range page.Events {
		attrs, err := json.Marshal(e.Attrs)
		if err != nil {
			return nil, err
		}
		out.Entries = append(out.Entries, &mastv1.AuditEntry{
			Id:           e.ID,
			Stream:       e.Stream,
			ActorKind:    string(e.Actor.Kind),
			ActorId:      e.Actor.ID,
			Action:       e.Action,
			ResourceType: e.Resource.Type,
			ResourceId:   e.Resource.ID,
			Outcome:      string(e.Outcome),
			Reason:       e.Reason,
			AttrsJson:    string(attrs),
			OccurredAt:   ts(e.OccurredAt),
		})
	}
	return out, nil
}

// Events implements mastv1.EventServiceServer.
type Events struct {
	mastv1.UnimplementedEventServiceServer
	Service *appevents.Service
	Auth    *Auth
}

func (s *Events) RegisterSchema(ctx context.Context, r *mastv1.RegisterSchemaRequest) (*mastv1.EventSchema, error) {
	who, err := s.Auth.Require(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	fields := make([]evdomain.Field, 0, len(r.GetFields()))
	for _, f := range r.GetFields() {
		fields = append(fields, evdomain.Field{
			Name:       f.GetName(),
			Type:       fieldTypeFromPB(f.GetType()),
			Required:   f.GetRequired(),
			EnumValues: f.GetEnumValues(),
		})
	}
	sc, err := s.Service.RegisterSchema(ctx, evdomain.Schema{
		AppID:       r.GetAppId(),
		Name:        r.GetName(),
		Description: r.GetDescription(),
		Strict:      r.GetStrict(),
		Fields:      fields,
	}, who.Actor)
	if err != nil {
		return nil, err
	}
	return schemaToPB(sc), nil
}

func (s *Events) ListSchemas(ctx context.Context, r *mastv1.ListSchemasRequest) (*mastv1.ListSchemasResponse, error) {
	if _, err := s.Auth.Require(ctx, r.GetAppId()); err != nil {
		return nil, err
	}
	list, err := s.Service.ListSchemas(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	out := &mastv1.ListSchemasResponse{}
	for _, sc := range list {
		out.Schemas = append(out.Schemas, schemaToPB(sc))
	}
	return out, nil
}

func (s *Events) DeleteSchema(ctx context.Context, r *mastv1.DeleteSchemaRequest) (*mastv1.DeleteSchemaResponse, error) {
	who, err := s.Auth.Require(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	deleted, err := s.Service.DeleteSchema(ctx, r.GetAppId(), r.GetName(), who.Actor)
	if err != nil {
		return nil, err
	}
	return &mastv1.DeleteSchemaResponse{Deleted: deleted}, nil
}

func (s *Events) IngestEvents(ctx context.Context, r *mastv1.IngestEventsRequest) (*mastv1.IngestEventsResponse, error) {
	envs := make([]string, 0, len(r.GetEvents()))
	for _, in := range r.GetEvents() {
		envs = append(envs, cmp.Or(in.GetEnv(), evdomain.DefaultEnv))
	}
	who, err := s.Auth.Require(ctx, r.GetAppId(), envs...)
	if err != nil {
		return nil, err
	}
	batch := make([]evdomain.Event, 0, len(r.GetEvents()))
	for _, in := range r.GetEvents() {
		var props map[string]any
		if in.GetPropertiesJson() != "" {
			if err := json.Unmarshal([]byte(in.GetPropertiesJson()), &props); err != nil {
				props = map[string]any{"_raw_invalid_json": in.GetPropertiesJson()}
			}
		}
		var val *float64
		if in.GetHasValue() {
			v := in.GetValue()
			val = &v
		}
		var occ time.Time
		if in.GetOccurredAt() != nil {
			occ = in.GetOccurredAt().AsTime()
		}
		ev := evdomain.Event{
			EventID:     in.GetEventId(),
			Env:         in.GetEnv(),
			Name:        in.GetName(),
			SubjectID:   in.GetSubjectId(),
			AnonymousID: in.GetAnonymousId(),
			OrgID:       in.GetOrgId(),
			Source:      in.GetSource(),
			Value:       val,
			Properties:  props,
			OccurredAt:  occ,
		}
		if ev.Managed() && !who.canReportManaged() {
			return nil, errForbidden
		}
		batch = append(batch, ev)
	}
	var sentAt time.Time
	if r.GetSentAt() != nil {
		sentAt = r.GetSentAt().AsTime()
	}
	var res appevents.IngestResult
	if own := who.Own; own != nil {
		res, err = s.Service.IngestFrom(ctx, r.GetAppId(), appevents.Reporter{SubjectID: own.UserID, OrgID: own.OrganizationID}, batch, sentAt)
	} else {
		res, err = s.Service.IngestBatch(ctx, r.GetAppId(), batch, sentAt)
	}
	if err != nil {
		return nil, err
	}
	return &mastv1.IngestEventsResponse{
		Accepted:     int32(min(res.Accepted, 1<<30)),     //nolint:gosec // Bounded.
		Deduplicated: int32(min(res.Deduplicated, 1<<30)), //nolint:gosec // Bounded.
		Rejected:     int32(min(res.Rejected, 1<<30)),     //nolint:gosec // Bounded.
		Errors:       res.Errors,
	}, nil
}

func (s *Events) AliasIdentity(ctx context.Context, r *mastv1.AliasIdentityRequest) (*mastv1.AliasIdentityResponse, error) {
	// The link holds in every environment of the app, as its users do.
	who, err := s.Auth.Require(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	if evdomain.ManagedVisitor(r.GetAnonymousId()) {
		if !who.canReportManaged() {
			return nil, errForbidden
		}
		if err := s.Service.ClaimIdentity(ctx, r.GetAppId(), r.GetAnonymousId(), r.GetSubjectId()); err != nil {
			return nil, err
		}
		return &mastv1.AliasIdentityResponse{Linked: true}, nil
	}
	if own := who.Own; own != nil {
		if id := r.GetSubjectId(); id != "" && id != own.UserID {
			return nil, errOtherUser
		}
		if err := s.Service.ClaimIdentity(ctx, r.GetAppId(), r.GetAnonymousId(), own.UserID); err != nil {
			return nil, err
		}
		return &mastv1.AliasIdentityResponse{Linked: true}, nil
	}
	if err := s.Service.AliasIdentity(ctx, r.GetAppId(), r.GetAnonymousId(), r.GetSubjectId()); err != nil {
		return nil, err
	}
	return &mastv1.AliasIdentityResponse{Linked: true}, nil
}

func (s *Events) ListRecentEvents(ctx context.Context, r *mastv1.ListRecentEventsRequest) (*mastv1.ListRecentEventsResponse, error) {
	if _, err := s.Auth.Require(ctx, r.GetAppId()); err != nil {
		return nil, err
	}
	list, next, err := s.Service.ListRecentEvents(ctx, r.GetAppId(), r.GetEnv(), r.GetName(), r.GetSubjectId(), r.GetPageToken(), int(r.GetLimit()))
	if err != nil {
		return nil, err
	}
	out := &mastv1.ListRecentEventsResponse{NextPageToken: next}
	for _, ev := range list {
		props, err := json.Marshal(ev.Properties)
		if err != nil {
			return nil, err
		}
		var val float64
		hasVal := false
		if ev.Value != nil {
			val = *ev.Value
			hasVal = true
		}
		out.Events = append(out.Events, &mastv1.StoredEvent{
			EventId:        ev.EventID,
			AppId:          ev.AppID,
			Env:            ev.Env,
			Name:           ev.Name,
			SubjectId:      ev.SubjectID,
			AnonymousId:    ev.AnonymousID,
			OrgId:          ev.OrgID,
			Source:         ev.Source,
			Value:          val,
			HasValue:       hasVal,
			PropertiesJson: string(props),
			OccurredAt:     ts(ev.OccurredAt),
			ReceivedAt:     ts(ev.ReceivedAt),
		})
	}
	return out, nil
}

func (s *Events) ListIngestErrors(ctx context.Context, r *mastv1.ListIngestErrorsRequest) (*mastv1.ListIngestErrorsResponse, error) {
	if _, err := s.Auth.Require(ctx, r.GetAppId()); err != nil {
		return nil, err
	}
	list, next, err := s.Service.ListIngestErrors(ctx, r.GetAppId(), r.GetPageToken(), int(r.GetLimit()))
	if err != nil {
		return nil, err
	}
	out := &mastv1.ListIngestErrorsResponse{NextPageToken: next}
	for _, e := range list {
		out.Errors = append(out.Errors, &mastv1.IngestErrorRecord{
			Id:          e.ID,
			AppId:       e.AppID,
			EventId:     e.EventID,
			EventName:   e.EventName,
			Reason:      e.Reason,
			PayloadJson: e.PayloadJSON,
			OccurredAt:  ts(e.OccurredAt),
		})
	}
	return out, nil
}

func (s *Events) QueryMetricSeries(ctx context.Context, r *mastv1.QueryMetricSeriesRequest) (*mastv1.QueryMetricSeriesResponse, error) {
	if _, err := s.Auth.Require(ctx, r.GetAppId()); err != nil {
		return nil, err
	}
	var start, end time.Time
	if r.GetStartTime() != nil {
		start = r.GetStartTime().AsTime()
	}
	if r.GetEndTime() != nil {
		end = r.GetEndTime().AsTime()
	}
	pts, err := s.Service.QueryMetricSeries(ctx, r.GetAppId(), r.GetEnv(), r.GetEventName(), r.GetGranularity(), start, end)
	if err != nil {
		return nil, err
	}
	out := &mastv1.QueryMetricSeriesResponse{}
	for _, p := range pts {
		out.Points = append(out.Points, &mastv1.MetricPoint{
			Bucket:         ts(p.Bucket),
			Count:          p.Count,
			UniqueSubjects: p.UniqueSubjects,
			ValueSum:       p.ValueSum,
		})
	}
	return out, nil
}

// Experiments implements mastv1.ExperimentServiceServer.
type Experiments struct {
	mastv1.UnimplementedExperimentServiceServer
	Service *appexp.Service
	Auth    *Auth
}

func (s *Experiments) CreateExperiment(ctx context.Context, r *mastv1.CreateExperimentRequest) (*mastv1.Experiment, error) {
	who, err := s.Auth.Require(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	weights := make([]expdomain.VariantWeight, 0, len(r.GetExpectedWeights()))
	for _, vw := range r.GetExpectedWeights() {
		weights = append(weights, expdomain.VariantWeight{Variant: vw.GetVariant(), Weight: vw.GetWeight()})
	}
	guardrails := make([]expdomain.MetricDefinition, 0, len(r.GetGuardrailMetrics()))
	for _, gm := range r.GetGuardrailMetrics() {
		guardrails = append(guardrails, metricFromPB(gm))
	}
	exp, err := s.Service.Create(ctx, expdomain.Experiment{
		AppID:            r.GetAppId(),
		Env:              r.GetEnv(),
		Name:             r.GetName(),
		Hypothesis:       r.GetHypothesis(),
		FlagKey:          r.GetFlagKey(),
		ControlVariant:   r.GetControlVariant(),
		ExpectedWeights:  weights,
		PrimaryMetric:    metricFromPB(r.GetPrimaryMetric()),
		GuardrailMetrics: guardrails,
	}, who.Actor)
	if err != nil {
		return nil, err
	}
	return experimentToPB(exp), nil
}

func (s *Experiments) GetExperiment(ctx context.Context, r *mastv1.GetExperimentRequest) (*mastv1.Experiment, error) {
	if _, err := s.Auth.Require(ctx, r.GetAppId()); err != nil {
		return nil, err
	}
	exp, err := s.Service.Get(ctx, r.GetAppId(), r.GetEnv(), r.GetId())
	if err != nil {
		return nil, err
	}
	return experimentToPB(exp), nil
}

func (s *Experiments) ListExperiments(ctx context.Context, r *mastv1.ListExperimentsRequest) (*mastv1.ListExperimentsResponse, error) {
	if _, err := s.Auth.Require(ctx, r.GetAppId()); err != nil {
		return nil, err
	}
	list, err := s.Service.List(ctx, r.GetAppId(), r.GetEnv())
	if err != nil {
		return nil, err
	}
	out := &mastv1.ListExperimentsResponse{}
	for _, exp := range list {
		out.Experiments = append(out.Experiments, experimentToPB(exp))
	}
	return out, nil
}

func (s *Experiments) StartExperiment(ctx context.Context, r *mastv1.StartExperimentRequest) (*mastv1.Experiment, error) {
	who, err := s.Auth.Require(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	exp, err := s.Service.Start(ctx, r.GetAppId(), r.GetEnv(), r.GetId(), who.Actor)
	if err != nil {
		return nil, err
	}
	return experimentToPB(exp), nil
}

func (s *Experiments) PauseExperiment(ctx context.Context, r *mastv1.PauseExperimentRequest) (*mastv1.Experiment, error) {
	who, err := s.Auth.Require(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	exp, err := s.Service.Pause(ctx, r.GetAppId(), r.GetEnv(), r.GetId(), who.Actor)
	if err != nil {
		return nil, err
	}
	return experimentToPB(exp), nil
}

func (s *Experiments) ConcludeExperiment(ctx context.Context, r *mastv1.ConcludeExperimentRequest) (*mastv1.Experiment, error) {
	who, err := s.Auth.Require(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	exp, err := s.Service.Conclude(ctx, r.GetAppId(), r.GetEnv(), r.GetId(), r.GetWinningVariant(), r.GetConclusion(), who.Actor)
	if err != nil {
		return nil, err
	}
	return experimentToPB(exp), nil
}

func (s *Experiments) GetExperimentResults(ctx context.Context, r *mastv1.GetExperimentResultsRequest) (*mastv1.ExperimentResults, error) {
	if _, err := s.Auth.Require(ctx, r.GetAppId()); err != nil {
		return nil, err
	}
	res, err := s.Service.GetResults(ctx, r.GetAppId(), r.GetEnv(), r.GetId())
	if err != nil {
		return nil, err
	}
	return resultsToPB(res), nil
}

// Conversion helpers.

func ts(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

func draftToPB(d flagdomain.Draft) *mastv1.Draft {
	return &mastv1.Draft{
		AppId:        d.AppID,
		Env:          d.Env,
		DocumentJson: d.RawJSON,
		BaseVersion:  d.BaseVersion,
		Revision:     d.Revision,
		UpdatedBy:    d.UpdatedBy,
		UpdatedAt:    ts(d.UpdatedAt),
		Unreadable:   d.Unreadable,
	}
}

func releaseToPB(r flagdomain.Release) *mastv1.Release {
	flags := make([]*mastv1.ReleasedFlag, 0, len(r.Flags))
	for _, f := range r.Flags {
		flags = append(flags, &mastv1.ReleasedFlag{Key: f.Key, Killed: f.Killed})
	}
	return &mastv1.Release{
		AppId:        r.AppID,
		Env:          r.Env,
		Version:      r.Version,
		DocumentJson: r.RawJSON,
		Sha256:       r.SHA256,
		Comment:      r.Comment,
		PublishedBy:  r.PublishedBy,
		PublishedAt:  ts(r.PublishedAt),
		Unreadable:   r.Unreadable,
		KilledBeside: r.KilledBeside,
		Flags:        flags,
	}
}

func instanceToPB(st flagdomain.InstanceStatus) *mastv1.InstanceStatus {
	return &mastv1.InstanceStatus{
		AppId:           st.AppID,
		Env:             st.Env,
		InstanceId:      st.InstanceID,
		Service:         st.Service,
		AppliedVersion:  st.AppliedVersion,
		RejectedVersion: st.RejectedVersion,
		RejectReason:    st.RejectReason,
		SdkVersion:      st.SDKVersion,
		TakesKills:      st.TakesKills,
		LastSeenAt:      ts(st.LastSeenAt),
	}
}

func changeKindToPB(k flagdomain.ChangeKind) mastv1.ChangeKind {
	switch k {
	case flagdomain.ChangeAdded:
		return mastv1.ChangeKind_CHANGE_KIND_ADDED
	case flagdomain.ChangeUpdated:
		return mastv1.ChangeKind_CHANGE_KIND_UPDATED
	case flagdomain.ChangeRemoved:
		return mastv1.ChangeKind_CHANGE_KIND_REMOVED
	default:
		return mastv1.ChangeKind_CHANGE_KIND_UNSPECIFIED
	}
}

func callerFromPB(c *mastv1.CallerContext) vane.Context {
	if c == nil {
		return vane.Context{}
	}
	return vane.Context{
		Subject:       c.GetSubject(),
		App:           c.GetApp(),
		Org:           c.GetOrg(),
		Roles:         c.GetRoles(),
		OrgRoles:      c.GetOrgRoles(),
		Scopes:        c.GetScopes(),
		AuthMethod:    c.GetAuthMethod(),
		Platform:      c.GetPlatform(),
		ClientVersion: c.GetClientVersion(),
		Attrs:         c.GetAttrs(),
	}
}

func fieldTypeFromPB(t mastv1.SchemaFieldType) evdomain.FieldType {
	switch t {
	case mastv1.SchemaFieldType_SCHEMA_FIELD_TYPE_STRING:
		return evdomain.FieldString
	case mastv1.SchemaFieldType_SCHEMA_FIELD_TYPE_NUMBER:
		return evdomain.FieldNumber
	case mastv1.SchemaFieldType_SCHEMA_FIELD_TYPE_BOOL:
		return evdomain.FieldBool
	default:
		return ""
	}
}

func fieldTypeToPB(t evdomain.FieldType) mastv1.SchemaFieldType {
	switch t {
	case evdomain.FieldString:
		return mastv1.SchemaFieldType_SCHEMA_FIELD_TYPE_STRING
	case evdomain.FieldNumber:
		return mastv1.SchemaFieldType_SCHEMA_FIELD_TYPE_NUMBER
	case evdomain.FieldBool:
		return mastv1.SchemaFieldType_SCHEMA_FIELD_TYPE_BOOL
	default:
		return mastv1.SchemaFieldType_SCHEMA_FIELD_TYPE_UNSPECIFIED
	}
}

func schemaToPB(sc evdomain.Schema) *mastv1.EventSchema {
	out := &mastv1.EventSchema{
		AppId:       sc.AppID,
		Name:        sc.Name,
		Description: sc.Description,
		Strict:      sc.Strict,
		UpdatedAt:   ts(sc.UpdatedAt),
	}
	for _, f := range sc.Fields {
		out.Fields = append(out.Fields, &mastv1.SchemaField{
			Name:       f.Name,
			Type:       fieldTypeToPB(f.Type),
			Required:   f.Required,
			EnumValues: f.EnumValues,
		})
	}
	return out
}

func metricFromPB(m *mastv1.MetricDefinition) expdomain.MetricDefinition {
	if m == nil {
		return expdomain.MetricDefinition{}
	}
	kind := expdomain.MetricConversion
	if m.GetKind() == mastv1.MetricKind_METRIC_KIND_MEAN {
		kind = expdomain.MetricMean
	}
	return expdomain.MetricDefinition{
		Name:          m.GetName(),
		EventName:     m.GetEventName(),
		Kind:          kind,
		Guardrail:     m.GetGuardrail(),
		WindowSeconds: m.GetWindowSeconds(),
	}
}

func metricToPB(m expdomain.MetricDefinition) *mastv1.MetricDefinition {
	kind := mastv1.MetricKind_METRIC_KIND_CONVERSION
	if m.Kind == expdomain.MetricMean {
		kind = mastv1.MetricKind_METRIC_KIND_MEAN
	}
	return &mastv1.MetricDefinition{
		Name:          m.Name,
		EventName:     m.EventName,
		Kind:          kind,
		Guardrail:     m.Guardrail,
		WindowSeconds: m.WindowSeconds,
	}
}

func experimentToPB(e expdomain.Experiment) *mastv1.Experiment {
	state := mastv1.ExperimentState_EXPERIMENT_STATE_DRAFT
	switch e.State {
	case expdomain.StateRunning:
		state = mastv1.ExperimentState_EXPERIMENT_STATE_RUNNING
	case expdomain.StatePaused:
		state = mastv1.ExperimentState_EXPERIMENT_STATE_PAUSED
	case expdomain.StateConcluded:
		state = mastv1.ExperimentState_EXPERIMENT_STATE_CONCLUDED
	}
	out := &mastv1.Experiment{
		Id:             e.ID,
		AppId:          e.AppID,
		Env:            e.Env,
		Name:           e.Name,
		Hypothesis:     e.Hypothesis,
		FlagKey:        e.FlagKey,
		ControlVariant: e.ControlVariant,
		PrimaryMetric:  metricToPB(e.PrimaryMetric),
		State:          state,
		WinningVariant: e.WinningVariant,
		Conclusion:     e.Conclusion,
		StartedAt:      ts(e.StartedAt),
		EndedAt:        ts(e.EndedAt),
		CreatedAt:      ts(e.CreatedAt),
		UpdatedAt:      ts(e.UpdatedAt),
	}
	for _, vw := range e.ExpectedWeights {
		out.ExpectedWeights = append(out.ExpectedWeights, &mastv1.VariantWeight{Variant: vw.Variant, Weight: vw.Weight})
	}
	for _, gm := range e.GuardrailMetrics {
		out.GuardrailMetrics = append(out.GuardrailMetrics, metricToPB(gm))
	}
	return out
}

func resultsToPB(r expdomain.Results) *mastv1.ExperimentResults {
	out := &mastv1.ExperimentResults{
		ExperimentId: r.ExperimentID,
		Srm: &mastv1.SRMCheck{
			ChiSquare:      r.SRM.ChiSquare,
			PValue:         r.SRM.PValue,
			Mismatch:       r.SRM.Mismatch,
			TotalExposures: r.SRM.TotalExposures,
		},
		Primary:    metricResultToPB(r.Primary),
		ComputedAt: ts(r.ComputedAt),
	}
	for _, gm := range r.Guardrails {
		out.Guardrails = append(out.Guardrails, metricResultToPB(gm))
	}
	return out
}

func metricResultToPB(mr expdomain.MetricResult) *mastv1.MetricResult {
	out := &mastv1.MetricResult{Metric: metricToPB(mr.Metric)}
	for _, v := range mr.Variants {
		out.Variants = append(out.Variants, &mastv1.VariantMetricStats{
			Variant:      v.Variant,
			Exposures:    v.Exposures,
			Conversions:  v.Conversions,
			Mean:         v.Mean,
			Variance:     v.Variance,
			Lift:         v.Lift,
			RelativeLift: v.RelativeLift,
			CiLow:        v.CILow,
			CiHigh:       v.CIHigh,
			PValue:       v.PValue,
			Significant:  v.Significant,
		})
	}
	return out
}
