package tracestudy

import (
	"math"
	"testing"

	"github.com/anishc23/k8s-cost-optimizer/internal/model"
	"github.com/anishc23/k8s-cost-optimizer/internal/trace"
)

// shifting returns a service whose usage triples on the given day and stays there.
func shifting(id string, days, at int) *trace.Container {
	n := days * day
	c := &trace.Container{ID: id, Group: id, CPURequest: 1000, MemRequest: 1 << 30,
		CPU: flat(n, 100), CPUPeak: flat(n, 100), Mem: flat(n, 1<<26), MemPeak: flat(n, 1<<26)}
	for i := at * day; i < n; i++ {
		c.CPU[i] *= 3
	}
	return c
}

func driftRow(t *testing.T, rows []DriftRow, kind model.ResourceKind, policy string) DriftRow {
	t.Helper()
	for _, r := range rows {
		if r.Resource == kind && r.Policy == policy {
			return r
		}
	}
	t.Fatalf("no row for %s", policy)
	return DriftRow{}
}

func TestDriftPoliciesReactToALevelShift(t *testing.T) {
	// 8 days, 4 of them replayed; usage triples on day 5.
	rows := Drift(set(8*day, false, shifting("a", 8, 5)))
	static, daily := driftRow(t, rows, model.ResourceCPU, "static"), driftRow(t, rows, model.ResourceCPU, "daily")
	if static.FailLow != 0.75 {
		t.Errorf("static fails on %v of days, want the three after the shift", static.FailLow)
	}
	// Nothing can foresee the day of the shift itself.
	if daily.FailLow != 0.25 || math.Abs(daily.ChangeRate-1.0/3) > 1e-9 || math.Abs(daily.MedianAbsLog2Ratio-math.Log2(3)) > 1e-6 {
		t.Errorf("daily: %+v", daily)
	}
	if m := driftRow(t, rows, model.ResourceMemory, "daily"); m.FailLow != 0 || m.ChangeRate != 0 || math.Abs(m.Reserved-1.25/16) > 1e-6 {
		t.Errorf("steady memory: %+v", m)
	}
}

// A policy must not see the day it is judged on: usage in the last day can change
// only the failures, never what was reserved.
func TestDriftDoesNotLeakTheFuture(t *testing.T) {
	a := Drift(set(8*day, false, shifting("a", 8, 7), shifting("b", 8, 8)))
	b := Drift(set(8*day, false, shifting("a", 8, 8), shifting("b", 8, 8)))
	for i := range a {
		if a[i].Reserved != b[i].Reserved || a[i].ChangeRate != b[i].ChangeRate {
			t.Errorf("%s %s: reserved %v vs %v", a[i].Resource, a[i].Policy, a[i].Reserved, b[i].Reserved)
		}
	}
}
