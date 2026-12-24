package tracestudy

import (
	"math"

	"github.com/anishc23/k8s-cost-optimizer/internal/calibrate"
	"github.com/anishc23/k8s-cost-optimizer/internal/model"
)

// Floor is the smallest request considered, as a fraction of the declared one. It
// is the resolution of the Alibaba trace.
const Floor = 0.01

// Margin is a safety margin calibrated on one part of a dataset.
type Margin struct {
	Resource model.ResourceKind `json:"resource"`
	Base     string             `json:"base"`
	Alpha    float64            `json:"alpha"`
	// Episode and Half identify the calibration set. Half -1 means all services.
	Episode string `json:"episode"`
	Half    int    `json:"half"`
	N       int    `json:"n"`
	// Margin is null when no finite margin meets the target.
	Margin *float64 `json:"margin"`
}

// Primary reports whether a row belongs to the primary analysis: CPU statistics
// from step means, memory statistics from step peaks.
func (r Row) Primary() bool {
	return (r.Resource == model.ResourceCPU) == (r.FitOn == "mean")
}

// Need is the requirement matching the primary analysis.
func (r *Row) Need() float64 {
	if r.Resource == model.ResourceCPU {
		return r.NeedMean
	}
	return r.NeedPeak
}

// Margins calibrates a conformal margin for every base statistic, target and
// calibration set used in the analysis.
func Margins(rows []Row) []Margin {
	bases := []struct {
		name string
		of   func(Row) float64
	}{
		{"mean", func(r Row) float64 { return r.Mean }}, {"p50", func(r Row) float64 { return r.P50 }},
		{"p90", func(r Row) float64 { return r.P90 }}, {"p95", func(r Row) float64 { return r.P95 }},
		{"p99", func(r Row) float64 { return r.P99 }}, {"max", func(r Row) float64 { return r.Max }},
	}
	var out []Margin
	for _, kind := range []model.ResourceKind{model.ResourceCPU, model.ResourceMemory} {
		for _, b := range bases {
			for _, set := range []struct {
				episode string
				half    int
			}{{"main", 0}, {"main", -1}, {"prior", 0}, {"prior", -1}} {
				var scores []float64
				for _, r := range rows {
					if r.Primary() && r.Resource == kind && r.Episode == set.episode && (set.half < 0 || r.Half == set.half) {
						scores = append(scores, Score(b.of(r), r.Need()))
					}
				}
				for _, alpha := range []float64{0.01, 0.05, 0.10} {
					m := Margin{Resource: kind, Base: b.name, Alpha: alpha, Episode: set.episode, Half: set.half, N: len(scores)}
					if v, ok := calibrate.Margin(scores, alpha); ok && !math.IsInf(v, 1) {
						m.Margin = &v
					}
					out = append(out, m)
				}
			}
		}
	}
	return out
}

// Score is the margin over a statistic that would have been just enough.
func Score(statistic, need float64) float64 {
	switch {
	case need <= Floor:
		return 0 // the floor alone suffices
	case statistic <= 0:
		return math.Inf(1)
	}
	return need / statistic
}
