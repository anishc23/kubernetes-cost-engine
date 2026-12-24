// Package vpacompat checks internal/baseline against the recommender shipped in
// the Kubernetes Vertical Pod Autoscaler.
package vpacompat

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"k8s.io/autoscaler/vertical-pod-autoscaler/pkg/recommender/logic"
	"k8s.io/autoscaler/vertical-pod-autoscaler/pkg/recommender/model"

	"github.com/anishc23/k8s-cost-optimizer/internal/baseline"
)

func TestTargetsMatchUpstream(t *testing.T) {
	const margin, percentile = 0.15, 0.9
	cpuEstimator := logic.WithCPUMargin(margin, logic.NewPercentileCPUEstimator(percentile))
	memEstimator := logic.WithMemoryMargin(margin, logic.NewPercentileMemoryEstimator(percentile))

	rng := rand.New(rand.NewPCG(7, 11))
	for trial := range 300 {
		state := model.NewAggregateContainerState()
		container := model.NewContainerState(nil, state)
		ours := baseline.NewVPA()

		at := time.Date(2026, 1, 1, rng.IntN(24), rng.IntN(60), 0, 0, time.UTC)
		cpuScale := math.Exp(rng.NormFloat64()*2 - 1)
		memScale := math.Exp(rng.NormFloat64()*2 + 20)
		sigma := rng.Float64() * 1.5
		for range 1 + rng.IntN(4000) {
			// Upstream stores whole millicores and bytes.
			milli := math.Round(1000 * cpuScale * math.Exp(sigma*rng.NormFloat64()))
			bytes := math.Round(memScale * math.Exp(0.3*sigma*rng.NormFloat64()))
			container.AddSample(&model.ContainerUsageSample{MeasureStart: at, Usage: model.ResourceAmount(milli), Resource: model.ResourceCPU})
			container.AddSample(&model.ContainerUsageSample{MeasureStart: at, Usage: model.ResourceAmount(bytes), Resource: model.ResourceMemory})
			ours.AddCPU(at, milli)
			ours.AddMemory(at, bytes)
			at = at.Add(5 * time.Minute)
			if rng.IntN(500) == 0 {
				at = at.Add(time.Duration(rng.IntN(40)) * time.Hour) // an outage
			}
		}
		wantCPU := float64(cpuEstimator.GetCPUEstimation(state))
		wantMem := float64(memEstimator.GetMemoryEstimation(state))
		gotCPU, gotMem := ours.Target()
		// Upstream rounds down twice, to whole units before and after the margin.
		if math.Abs(gotCPU-wantCPU) > 2.2 {
			t.Errorf("trial %d: CPU %.2fm, upstream %.0fm", trial, gotCPU, wantCPU)
		}
		if math.Abs(gotMem-wantMem) > 2.2+1e-9*wantMem {
			t.Errorf("trial %d: memory %.0f, upstream %.0f", trial, gotMem, wantMem)
		}
	}
}
