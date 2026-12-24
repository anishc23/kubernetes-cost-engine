// Package calibrate chooses safety margins from evidence instead of by hand.
//
// A margin of 1.25 is a guess about how much larger next week's demand will be
// than last week's statistic. Every workload with history already contains one
// answer to that question: compute the statistic on the earlier part, and see how
// large a request the later part actually needed. The ratio of the two is the
// margin that workload required. Split conformal prediction turns a collection of
// such ratios into one margin with a stated failure rate.
//
// The guarantee: if the workload being sized is exchangeable with the n used for
// calibration, a request of margin x statistic is too small with probability at
// most alpha, whatever the demand distribution. It is an average over workloads,
// not a promise about any single one, and it fails when workloads change together
// between calibration and use. research/external_validation.md measures how well
// it holds.
package calibrate

import (
	"math"
	"sort"
)

// MemoryNeed is the smallest request that would have held the series: its
// maximum, because a single excursion is fatal.
func MemoryNeed(usage []float64) float64 {
	need := 0.0
	for _, v := range usage {
		need = math.Max(need, v)
	}
	return need
}

// CPUNeed is the smallest request that would have left at most maxUnserved of the
// series' total CPU work above it.
//
// Unserved work, sum(max(0, v-r)), falls continuously as r rises and is linear
// between consecutive sample values, so the threshold is found exactly.
func CPUNeed(usage []float64, maxUnserved float64) float64 {
	s := append([]float64(nil), usage...)
	sort.Sort(sort.Reverse(sort.Float64Slice(s)))
	total := 0.0
	for _, v := range s {
		total += v
	}
	budget := maxUnserved * total
	above := 0.0 // sum of the k largest samples
	for k, v := range s {
		// Lowering r to v leaves above - k*v unserved.
		if above-float64(k)*v > budget {
			return (above - budget) / float64(k)
		}
		above += v
	}
	if len(s) == 0 {
		return 0
	}
	// The answer lies below the smallest sample.
	return math.Max(0, (above-budget)/float64(len(s)))
}

// Margin returns the split-conformal margin for a target failure rate: the
// ceil((n+1)(1-alpha))-th smallest calibration score. ok is false when there are
// too few scores for the target, which needs n >= 1/alpha - 1; no finite margin
// then carries the guarantee.
func Margin(scores []float64, alpha float64) (margin float64, ok bool) {
	n := len(scores)
	// The small subtraction keeps an exact product such as 20 x 0.95 from being
	// rounded up past its true value.
	k := int(math.Ceil(float64(n+1)*(1-alpha) - 1e-9))
	if n == 0 || alpha <= 0 || k > n {
		return math.Inf(1), false
	}
	s := append([]float64(nil), scores...)
	sort.Float64s(s)
	return s[max(k, 1)-1], true
}
