package experiments

import (
	"math"
	"time"
)

const (
	// DefaultAlpha is the two-sided significance threshold for metric comparisons.
	DefaultAlpha = 0.05
	// DefaultSRMAlpha is the strict p-value threshold for Sample Ratio Mismatch alerts.
	DefaultSRMAlpha = 0.001
	// z95 is the 97.5th percentile of the standard normal distribution.
	z95 = 1.959963984540054
)

// SRMResult reports the Pearson chi-square goodness-of-fit test on exposure split.
type SRMResult struct {
	ChiSquare      float64
	PValue         float64
	Mismatch       bool
	TotalExposures int64
}

// VariantStats holds statistical summary for a single variant on one metric.
type VariantStats struct {
	Variant      string
	Exposures    int64
	Conversions  int64
	Mean         float64
	Variance     float64
	Lift         float64
	RelativeLift float64
	CILow        float64
	CIHigh       float64
	PValue       float64
	Significant  bool
}

// MetricResult holds stats for every variant on one metric.
type MetricResult struct {
	Metric   MetricDefinition
	Variants []VariantStats
}

// Results is the complete statistical report of an Experiment.
type Results struct {
	ExperimentID string
	SRM          SRMResult
	Primary      MetricResult
	Guardrails   []MetricResult
	ComputedAt   time.Time
}

// Evaluate computes SRM, primary metric stats, and guardrail metric stats.
func Evaluate(exp Experiment, exposures []Exposure, outcomes []OutcomeEvent, now time.Time) Results {
	first := DeduplicateExposures(exposures, exp.StartedAt, exp.EndedAt)
	variantOrder := make([]string, len(exp.ExpectedWeights))
	observedCounts := make(map[string]int64, len(exp.ExpectedWeights))
	for i, vw := range exp.ExpectedWeights {
		variantOrder[i] = vw.Variant
	}
	for _, ex := range first {
		observedCounts[ex.Variant]++
	}

	res := Results{
		ExperimentID: exp.ID,
		SRM:          CheckSRM(observedCounts, exp.ExpectedWeights),
		Primary:      evaluateMetric(exp, exp.PrimaryMetric, first, outcomes, variantOrder),
		Guardrails:   make([]MetricResult, 0, len(exp.GuardrailMetrics)),
		ComputedAt:   now.UTC(),
	}
	for _, gm := range exp.GuardrailMetrics {
		res.Guardrails = append(res.Guardrails, evaluateMetric(exp, gm, first, outcomes, variantOrder))
	}
	return res
}

func evaluateMetric(
	exp Experiment,
	metric MetricDefinition,
	first map[string]DeduplicatedExposure,
	outcomes []OutcomeEvent,
	variantOrder []string,
) MetricResult {
	samples := AttributeMetric(metric, first, outcomes, variantOrder, exp.EndedAt)
	control := samples[exp.ControlVariant]
	out := MetricResult{
		Metric:   metric,
		Variants: make([]VariantStats, 0, len(variantOrder)),
	}
	for _, v := range variantOrder {
		s := samples[v]
		if metric.Kind == MetricConversion {
			out.Variants = append(out.Variants, compareConversion(control, s, v == exp.ControlVariant))
		} else {
			out.Variants = append(out.Variants, compareMean(control, s, v == exp.ControlVariant))
		}
	}
	return out
}

func compareConversion(ctrl, treat *VariantSample, isControl bool) VariantStats {
	st := VariantStats{
		Variant:     treat.Variant,
		Exposures:   treat.Exposures,
		Conversions: treat.Conversions,
		PValue:      1.0,
	}
	if treat.Exposures > 0 {
		p := float64(treat.Conversions) / float64(treat.Exposures)
		st.Mean = p
		st.Variance = p * (1 - p)
	}
	if isControl || ctrl == nil || ctrl.Exposures == 0 || treat.Exposures == 0 {
		return st
	}
	p1 := float64(ctrl.Conversions) / float64(ctrl.Exposures)
	p2 := float64(treat.Conversions) / float64(treat.Exposures)
	diff := p2 - p1
	st.Lift = diff
	if p1 > 0 {
		st.RelativeLift = diff / p1
	}

	// Unpooled SE for 95% confidence interval.
	seCI := math.Sqrt(p1*(1-p1)/float64(ctrl.Exposures) + p2*(1-p2)/float64(treat.Exposures))
	st.CILow = diff - z95*seCI
	st.CIHigh = diff + z95*seCI

	// Pooled SE for two-proportion z-test.
	pPool := float64(ctrl.Conversions+treat.Conversions) / float64(ctrl.Exposures+treat.Exposures)
	sePool := math.Sqrt(pPool * (1 - pPool) * (1.0/float64(ctrl.Exposures) + 1.0/float64(treat.Exposures)))
	if sePool > 0 {
		z := math.Abs(diff) / sePool
		st.PValue = clampProb(math.Erfc(z / math.Sqrt2))
		st.Significant = st.PValue < DefaultAlpha
	}
	return st
}

func compareMean(ctrl, treat *VariantSample, isControl bool) VariantStats {
	m2, v2 := meanAndVariance(treat.Values)
	st := VariantStats{
		Variant:     treat.Variant,
		Exposures:   treat.Exposures,
		Conversions: treat.Conversions,
		Mean:        m2,
		Variance:    v2,
		PValue:      1.0,
	}
	if isControl || ctrl == nil || ctrl.Exposures < 2 || treat.Exposures < 2 {
		return st
	}
	m1, v1 := meanAndVariance(ctrl.Values)
	diff := m2 - m1
	st.Lift = diff
	// Next to a mean of almost nothing it can be more than a float64 holds.
	if r := diff / math.Abs(m1); m1 != 0 && !math.IsInf(r, 0) {
		st.RelativeLift = r
	}
	n1, n2 := float64(ctrl.Exposures), float64(treat.Exposures)
	se2 := v1/n1 + v2/n2
	if se2 <= 0 {
		return st
	}
	se := math.Sqrt(se2)
	st.CILow = diff - z95*se
	st.CIHigh = diff + z95*se

	// Welch-Satterthwaite degrees of freedom.
	num := se2 * se2
	den := (v1*v1)/(n1*n1*(n1-1)) + (v2*v2)/(n2*n2*(n2-1))
	df := num / den
	tStat := math.Abs(diff) / se
	st.PValue = clampProb(studentTTwoSidedP(tStat, df))
	st.Significant = st.PValue < DefaultAlpha
	return st
}

// CheckSRM runs Pearson's chi-square goodness-of-fit test on observed exposure
// counts versus expected weights. Mismatch is flagged when p < 0.001.
func CheckSRM(observed map[string]int64, expected []VariantWeight) SRMResult {
	var total int64
	var weightSum float64
	for _, vw := range expected {
		weightSum += vw.Weight
		total += observed[vw.Variant]
	}
	res := SRMResult{TotalExposures: total, PValue: 1.0}
	if total == 0 || weightSum <= 0 || len(expected) < 2 {
		return res
	}
	var chi2 float64
	for _, vw := range expected {
		expCount := float64(total) * (vw.Weight / weightSum)
		if expCount <= 0 {
			continue
		}
		diff := float64(observed[vw.Variant]) - expCount
		chi2 += (diff * diff) / expCount
	}
	df := float64(len(expected) - 1)
	res.ChiSquare = chi2
	res.PValue = clampProb(chiSquareSurvival(chi2, df))
	res.Mismatch = total >= 20 && res.PValue < DefaultSRMAlpha
	return res
}

func meanAndVariance(vals []float64) (mean, variance float64) {
	n := len(vals)
	if n == 0 {
		return 0, 0
	}
	// Welford's single-pass algorithm for numerical stability.
	var m2 float64
	for i, x := range vals {
		delta := x - mean
		mean += delta / float64(i+1)
		delta2 := x - mean
		m2 += delta * delta2
	}
	if n < 2 {
		return mean, 0
	}
	return mean, m2 / float64(n-1)
}

func clampProb(p float64) float64 {
	if math.IsNaN(p) {
		return 1
	}
	if p < 0 {
		return 0
	}
	if p > 1 {
		return 1
	}
	return p
}

// studentTTwoSidedP returns the two-sided p-value P(|T_df| >= |t|) using
// the regularized incomplete beta function: I_{df/(df+t^2)}(df/2, 1/2).
func studentTTwoSidedP(t, df float64) float64 {
	if df <= 0 || math.IsNaN(t) || math.IsNaN(df) {
		return 1
	}
	x := df / (df + t*t)
	return regIncBeta(df/2.0, 0.5, x)
}

// chiSquareSurvival returns P(X >= x) for X ~ ChiSquare(df) via the
// regularized upper incomplete gamma function Q(df/2, x/2).
func chiSquareSurvival(x, df float64) float64 {
	if x <= 0 {
		return 1
	}
	if df <= 0 {
		return 0
	}
	return regUpperGamma(df/2.0, x/2.0)
}

// regUpperGamma computes Q(a, x) = Gamma(a, x) / Gamma(a).
func regUpperGamma(a, x float64) float64 {
	if x < 0 || a <= 0 {
		return 1
	}
	if x == 0 {
		return 1
	}
	const eps = 1e-12
	const maxIter = 500
	lg, _ := math.Lgamma(a)

	if x < a+1.0 {
		// Series representation for P(a, x), then Q = 1 - P.
		ap := a
		sum := 1.0 / a
		del := sum
		for range maxIter {
			ap++
			del *= x / ap
			sum += del
			if math.Abs(del) < math.Abs(sum)*eps {
				break
			}
		}
		p := sum * math.Exp(-x+a*math.Log(x)-lg)
		return clampProb(1.0 - p)
	}

	// Lentz's continued fraction for Q(a, x).
	const fpMin = 1e-300
	b := x + 1.0 - a
	c := 1.0 / fpMin
	d := 1.0 / b
	h := d
	for i := 1; i <= maxIter; i++ {
		an := -float64(i) * (float64(i) - a)
		b += 2.0
		d = an*d + b
		if math.Abs(d) < fpMin {
			d = fpMin
		}
		c = b + an/c
		if math.Abs(c) < fpMin {
			c = fpMin
		}
		d = 1.0 / d
		del := d * c
		h *= del
		if math.Abs(del-1.0) < eps {
			break
		}
	}
	return clampProb(math.Exp(-x+a*math.Log(x)-lg) * h)
}

// regIncBeta computes the regularized incomplete beta function I_x(a, b).
func regIncBeta(a, b, x float64) float64 {
	if x <= 0 {
		return 0
	}
	if x >= 1 {
		return 1
	}
	lga, _ := math.Lgamma(a)
	lgb, _ := math.Lgamma(b)
	lgab, _ := math.Lgamma(a + b)
	bt := math.Exp(lgab - lga - lgb + a*math.Log(x) + b*math.Log(1.0-x))
	if x < (a+1.0)/(a+b+2.0) {
		return clampProb(bt * betaCF(a, b, x) / a)
	}
	return clampProb(1.0 - bt*betaCF(b, a, 1.0-x)/b)
}

func betaCF(a, b, x float64) float64 {
	const eps = 1e-12
	const fpMin = 1e-300
	const maxIter = 500

	qab := a + b
	qap := a + 1.0
	qam := a - 1.0
	c := 1.0
	d := 1.0 - qab*x/qap
	if math.Abs(d) < fpMin {
		d = fpMin
	}
	d = 1.0 / d
	h := d
	for m := 1; m <= maxIter; m++ {
		mf := float64(m)
		m2 := 2.0 * mf
		aa := mf * (b - mf) * x / ((qam + m2) * (a + m2))
		d = 1.0 + aa*d
		if math.Abs(d) < fpMin {
			d = fpMin
		}
		c = 1.0 + aa/c
		if math.Abs(c) < fpMin {
			c = fpMin
		}
		d = 1.0 / d
		h *= d * c

		aa = -(a + mf) * (qab + mf) * x / ((a + m2) * (qap + m2))
		d = 1.0 + aa*d
		if math.Abs(d) < fpMin {
			d = fpMin
		}
		c = 1.0 + aa/c
		if math.Abs(c) < fpMin {
			c = fpMin
		}
		d = 1.0 / d
		del := d * c
		h *= del
		if math.Abs(del-1.0) < eps {
			break
		}
	}
	return h
}
