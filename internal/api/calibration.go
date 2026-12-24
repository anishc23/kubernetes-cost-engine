package api

import (
	"math"
	"time"

	"github.com/anishc23/k8s-cost-optimizer/internal/calibrate"
	"github.com/anishc23/k8s-cost-optimizer/internal/model"
	"github.com/anishc23/k8s-cost-optimizer/internal/recommender"
)

// Calibration derives safety margins from the cluster's own recent past.
//
// Each cycle backtests every workload and collects the margin it would have
// needed. The conformal quantile of those becomes the margin for the next cycle.
// Using the previous cycle's result means no series has to be kept in memory;
// margins move over days, and cycles are minutes apart.
type Calibration struct {
	// TargetFailureRate is the share of workloads allowed to outgrow their
	// request within Horizon.
	TargetFailureRate float64
	// Horizon is how far ahead a recommendation must hold.
	Horizon time.Duration
}

// MarginStatus describes the margin in force for one resource.
type MarginStatus struct {
	Margin float64 `json:"margin"`
	// Calibrated is false while the configured margin is in use, because too few
	// workloads have enough history.
	Calibrated bool `json:"calibrated"`
	Workloads  int  `json:"workloads"`
}

// marginGrid rounds margins up, so that estimation noise between cycles does not
// change every recommendation.
const marginGrid = 0.05

// scores collects one workload's required margins during a cycle.
type scores struct{ cpu, memory []float64 }

// backtest scores a workload, leaving out containers whose usage was pressed
// against a limit: what they needed is unknown, and what was observed would bias
// the margin downwards.
func (c Calibration) backtest(e *recommender.Engine, w model.Workload) scores {
	var s scores
	for _, ct := range w.Containers {
		ev, _ := w.EvidenceFor(ct.Name)
		if ev.CPUThrottledRatio <= 0.05 {
			if m, ok := e.RequiredMargin(model.ResourceCPU, ct.CPU, c.Horizon); ok {
				s.cpu = append(s.cpu, m)
			}
		}
		if ev.OOMKills == 0 {
			if m, ok := e.RequiredMargin(model.ResourceMemory, ct.Memory, c.Horizon); ok {
				s.memory = append(s.memory, m)
			}
		}
	}
	return s
}

// next returns the policy for the following cycle.
func (c Calibration) next(base recommender.Policy, s scores) (recommender.Policy, map[string]MarginStatus) {
	p := base
	margin := func(scores []float64, configured float64) (float64, MarginStatus) {
		m, ok := calibrate.Margin(scores, c.TargetFailureRate)
		if !ok {
			return configured, MarginStatus{Margin: configured, Workloads: len(scores)}
		}
		// A margin under 1 would recommend less than the statistic itself, which
		// the engine refuses.
		m = math.Max(1, math.Ceil(m/marginGrid-1e-9)*marginGrid)
		return m, MarginStatus{Margin: m, Calibrated: true, Workloads: len(scores)}
	}
	status := map[string]MarginStatus{}
	p.CPUSafetyFactor, status["cpu"] = margin(s.cpu, base.CPUSafetyFactor)
	p.MemorySafetyFactor, status["memory"] = margin(s.memory, base.MemorySafetyFactor)
	return p, status
}
