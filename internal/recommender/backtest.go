package recommender

import (
	"time"

	"github.com/anishc23/k8s-cost-optimizer/internal/calibrate"
	"github.com/anishc23/k8s-cost-optimizer/internal/model"
	"github.com/anishc23/k8s-cost-optimizer/internal/stats"
)

// MaxUnservedCPU is the share of CPU work a request may leave unserved and still
// count as sufficient when margins are calibrated. It is the CPU constraint used
// throughout the study.
const MaxUnservedCPU = 0.01

// RequiredMargin backtests the policy's statistic on one series: it fits on
// everything before the last horizon and returns the multiple of the statistic
// that the horizon then needed.
//
// ok is false when either part is too thin to say, or when the statistic is zero.
func (e *Engine) RequiredMargin(kind model.ResourceKind, s model.Series, horizon time.Duration) (margin float64, ok bool) {
	if s.Len() == 0 {
		return 0, false
	}
	cut := s.Samples[s.Len()-1].Timestamp.Add(-horizon)
	split := 0
	for split < s.Len() && !s.Samples[split].Timestamp.After(cut) {
		split++
	}
	past := model.Series{Resource: s.Resource, Step: s.Step, Samples: s.Samples[:split]}
	future := model.Series{Resource: s.Resource, Step: s.Step, Samples: s.Samples[split:]}
	// A past shorter than the horizon it must predict says more about the split
	// than about the workload.
	if past.Duration() < horizon || !e.sufficiency(past).Sufficient || !e.sufficiency(future).Sufficient {
		return 0, false
	}

	strategy, need := e.policy.CPUStrategy, calibrate.CPUNeed(future.Values(), MaxUnservedCPU)
	if kind == model.ResourceMemory {
		strategy, need = e.policy.MemoryStrategy, calibrate.MemoryNeed(future.Values())
	}
	statistic := e.registry.MustGet(strategy, 1).Target(
		stats.Summarize(past.Values(), past.Duration(), e.policy.PercentileMethod))
	if statistic <= 0 {
		return 0, false
	}
	return need / statistic, true
}
