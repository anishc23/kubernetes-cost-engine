package api

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/anishc23/k8s-cost-optimizer/internal/kube"
	"github.com/anishc23/k8s-cost-optimizer/internal/model"
	"github.com/anishc23/k8s-cost-optimizer/internal/promapi"
)

// growingSource gives every workload a different amount of late growth: workload
// i's final day runs at (1 + i/100) times its earlier usage.
type growingSource struct{ *fakeSource }

func (g growingSource) usage(q promapi.Query, base float64) model.Series {
	var i int
	for n := range 100 {
		if q.PodRegex == kube.PodRegexFor(model.Workload{Name: fmt.Sprintf("w%d", n), Kind: model.KindDeployment}) {
			i = n
		}
	}
	const n, late = 4 * 288, 288
	s := model.Series{Step: 5 * time.Minute}
	start := time.Now().Add(-n * s.Step)
	for k := range n {
		v := base
		if k >= n-late {
			v *= 1 + float64(i)/100
		}
		s.Samples = append(s.Samples, model.Sample{Timestamp: start.Add(time.Duration(k) * s.Step), Value: v})
	}
	return s
}

func (g growingSource) CPUUsage(_ context.Context, q promapi.Query) (model.Series, error) {
	return g.usage(q, 100), nil
}

func (g growingSource) MemoryUsage(_ context.Context, q promapi.Query) (model.Series, error) {
	return g.usage(q, 128<<20), nil
}

func calibratedService(t *testing.T, workloads int) *Service {
	t.Helper()
	objs := []runtimeObject{ns("app")}
	for i := range workloads {
		name := fmt.Sprintf("w%d", i)
		objs = append(objs, deployment("app", name, 1, "1", "1Gi"), healthyPod("app", name))
	}
	policy := testPolicy()
	policy.ObservationWindow = 7 * 24 * time.Hour
	svc := newTestService(t, objs, growingSource{newFakeSource(0, 0)}, policy)
	svc.calibration = &Calibration{TargetFailureRate: 0.1, Horizon: 24 * time.Hour}
	return svc
}

func TestCalibrationSetsTheNextCyclesMargin(t *testing.T) {
	svc := calibratedService(t, 39)
	if err := svc.Analyze(context.Background()); err != nil {
		t.Fatal(err)
	}
	first := svc.Snapshot().PolicyID
	// Margins needed are 1.00 to 1.38; the 90% conformal rank of 39 is the 36th,
	// 1.35, already on the rounding grid.
	m := svc.Margins()["memory"]
	if !m.Calibrated || math.Abs(m.Margin-1.35) > 1e-9 || m.Workloads != 39 {
		t.Errorf("memory margin %+v", m)
	}
	if err := svc.Analyze(context.Background()); err != nil {
		t.Fatal(err)
	}
	snap := svc.Snapshot()
	if snap.PolicyID == first {
		t.Error("the policy ID must change with the margins it identifies")
	}
	if got := snap.Recommendations[0].Containers[0].Memory.SafetyFactor; math.Abs(got-1.35) > 1e-9 {
		t.Errorf("second cycle used margin %v", got)
	}
}

func TestCalibrationNeedsEnoughWorkloads(t *testing.T) {
	svc := calibratedService(t, 5)
	if err := svc.Analyze(context.Background()); err != nil {
		t.Fatal(err)
	}
	if m := svc.Margins()["cpu"]; m.Calibrated || m.Margin != svc.configured.CPUSafetyFactor {
		t.Errorf("margin %+v from five workloads, want the configured one", m)
	}
}
