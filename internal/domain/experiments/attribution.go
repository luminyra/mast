package experiments

import "time"

// Exposure records that subject saw variant of an experiment's flag at ExposedAt.
type Exposure struct {
	SubjectID string
	Variant   string
	ExposedAt time.Time
}

// OutcomeEvent is a conversion or value event observed for a subject.
type OutcomeEvent struct {
	SubjectID  string
	EventName  string
	Value      float64
	HasValue   bool
	OccurredAt time.Time
}

// DeduplicatedExposure is the earliest exposure per subject, enforcing sticky attribution.
type DeduplicatedExposure struct {
	SubjectID string
	Variant   string
	FirstSeen time.Time
}

// DeduplicateExposures returns each subject's earliest exposure within [start, end].
// If end is zero, no upper bound is applied.
func DeduplicateExposures(exposures []Exposure, start, end time.Time) map[string]DeduplicatedExposure {
	first := make(map[string]DeduplicatedExposure, len(exposures))
	for _, ex := range exposures {
		if ex.SubjectID == "" || ex.Variant == "" {
			continue
		}
		if !start.IsZero() && ex.ExposedAt.Before(start) {
			continue
		}
		if !end.IsZero() && ex.ExposedAt.After(end) {
			continue
		}
		prev, exists := first[ex.SubjectID]
		if !exists || ex.ExposedAt.Before(prev.FirstSeen) {
			first[ex.SubjectID] = DeduplicatedExposure{
				SubjectID: ex.SubjectID,
				Variant:   ex.Variant,
				FirstSeen: ex.ExposedAt,
			}
		}
	}
	return first
}

// VariantSample holds per-variant aggregated observations for one metric.
type VariantSample struct {
	Variant     string
	Exposures   int64
	Conversions int64
	Values      []float64 // one value per exposed subject (0 for unexposed/missing)
}

// AttributeMetric attributes outcome events to exposed subjects using their
// first exposure timestamp and the metric's attribution window.
func AttributeMetric(
	metric MetricDefinition,
	firstExposures map[string]DeduplicatedExposure,
	outcomes []OutcomeEvent,
	expectedVariants []string,
	experimentEnd time.Time,
) map[string]*VariantSample {
	window := time.Duration(metric.WindowSeconds) * time.Second

	// Accumulate per-subject outcome within attribution window.
	converted := make(map[string]bool, len(firstExposures))
	valueSum := make(map[string]float64, len(firstExposures))

	for _, ev := range outcomes {
		if ev.EventName != metric.EventName {
			continue
		}
		ex, ok := firstExposures[ev.SubjectID]
		if !ok {
			continue
		}
		if ev.OccurredAt.Before(ex.FirstSeen) {
			continue
		}
		if !experimentEnd.IsZero() && ev.OccurredAt.After(experimentEnd) {
			continue
		}
		if window > 0 && ev.OccurredAt.After(ex.FirstSeen.Add(window)) {
			continue
		}
		converted[ev.SubjectID] = true
		if ev.HasValue {
			valueSum[ev.SubjectID] += ev.Value
		} else {
			valueSum[ev.SubjectID] += 1
		}
	}

	samples := make(map[string]*VariantSample, len(expectedVariants))
	for _, v := range expectedVariants {
		samples[v] = &VariantSample{Variant: v}
	}
	for subj, ex := range firstExposures {
		s, ok := samples[ex.Variant]
		if !ok {
			s = &VariantSample{Variant: ex.Variant}
			samples[ex.Variant] = s
		}
		s.Exposures++
		if converted[subj] {
			s.Conversions++
		}
		s.Values = append(s.Values, valueSum[subj])
	}
	return samples
}
