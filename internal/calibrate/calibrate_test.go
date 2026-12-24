package calibrate

import (
	"math"
	"math/rand/v2"
	"testing"
)

func unserved(usage []float64, r float64) float64 {
	over, total := 0.0, 0.0
	for _, v := range usage {
		over += math.Max(0, v-r)
		total += v
	}
	return over / total
}

func TestCPUNeedIsTheTightestFeasibleRequest(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for trial := range 200 {
		usage := make([]float64, 1+rng.IntN(300))
		for i := range usage {
			usage[i] = math.Exp(rng.NormFloat64() * 2)
		}
		for _, eps := range []float64{0, 0.01, 0.2} {
			need := CPUNeed(usage, eps)
			if got := unserved(usage, need); got > eps+1e-9 {
				t.Fatalf("trial %d eps %v: request %v leaves %v unserved", trial, eps, need, got)
			}
			if got := unserved(usage, need*0.999); need > 0 && got <= eps {
				t.Fatalf("trial %d eps %v: a smaller request also suffices", trial, eps)
			}
		}
	}
}

func TestNeedOfDegenerateSeries(t *testing.T) {
	if CPUNeed(nil, 0.01) != 0 || MemoryNeed(nil) != 0 || CPUNeed([]float64{0, 0}, 0.01) != 0 {
		t.Error("empty or idle series need nothing")
	}
	if got := CPUNeed([]float64{5, 5, 5}, 0); got != 5 {
		t.Errorf("constant series: %v", got)
	}
}

func TestMarginRank(t *testing.T) {
	s := make([]float64, 19)
	for i := range s {
		s[i] = float64(19 - i)
	}
	// ceil(20 x 0.95) = 19, the largest of 19 scores.
	if m, ok := Margin(s, 0.05); !ok || m != 19 {
		t.Errorf("margin = %v, %v", m, ok)
	}
	if _, ok := Margin(s[:18], 0.05); ok {
		t.Error("18 scores cannot support a 5% target")
	}
}

// The property the method is used for, on a heavy-tailed distribution it knows
// nothing about.
func TestMarginCoversExchangeableWorkloads(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	draw := func() float64 { return math.Pow(rng.Float64(), -1/1.2) } // Pareto, infinite variance
	const alpha, trials = 0.1, 20000
	failures := 0
	for range trials {
		scores := make([]float64, 60)
		for i := range scores {
			scores[i] = draw()
		}
		m, _ := Margin(scores, alpha)
		if draw() > m {
			failures++
		}
	}
	rate := float64(failures) / trials
	// Finite-sample theory: between alpha - 1/(n+1) and alpha.
	if rate > alpha+0.007 || rate < alpha-1.0/61-0.007 {
		t.Errorf("failure rate %.4f, want within [%.4f, %.4f]", rate, alpha-1.0/61, alpha)
	}
}
