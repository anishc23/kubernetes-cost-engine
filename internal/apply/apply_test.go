package apply

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/anishc23/k8s-cost-optimizer/internal/model"
)

var (
	now  = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	opts = Options{MaxDecreaseFraction: 0.5, MaxPerCycle: 10, Cooldown: 24 * time.Hour}
)

func workload(name string) model.Workload {
	return model.Workload{
		Namespace: "app", Name: name, Kind: model.KindDeployment,
		Labels:     map[string]string{OptInLabel: OptInValue},
		Containers: []model.Container{{Name: "app", Declared: model.ResourceRequests{CPURequest: 1000, MemoryRequest: 1 << 30}}},
	}
}

func recommendation(name string, cpu, mem model.ResourceRecommendation) model.WorkloadRecommendation {
	cpu.Resource, mem.Resource = model.ResourceCPU, model.ResourceMemory
	return model.WorkloadRecommendation{
		Namespace: "app", Name: name, Kind: model.KindDeployment,
		Containers: []model.ContainerRecommendation{{Container: "app", CPU: cpu, Memory: mem}},
	}
}

func change(d model.Decision, risk model.RiskLevel, current, target float64) model.ResourceRecommendation {
	return model.ResourceRecommendation{Decision: d, Risk: risk, Current: current, Target: target}
}

var hold = model.ResourceRecommendation{Decision: model.DecisionNoChange, Risk: model.RiskLow}

func TestPlanRefuses(t *testing.T) {
	dec := change(model.DecisionDecrease, model.RiskLow, 1000, 800)
	limit := model.Millicores(1100)
	recent := now.Add(-time.Hour)
	for _, tc := range []struct {
		name string
		edit func(*model.Workload)
		cpu  model.ResourceRecommendation
	}{
		{"no opt-in", func(w *model.Workload) { w.Labels = nil }, dec},
		{"opt-in label with another value", func(w *model.Workload) { w.Labels = map[string]string{OptInLabel: "true"} }, dec},
		{"cooldown", func(w *model.Workload) { w.LastApplied = &recent }, dec},
		{"blocked", nil, change(model.DecisionBlocked, model.RiskLow, 1000, 1000)},
		{"insufficient data", nil, change(model.DecisionInsufficientData, model.RiskUnknown, 1000, 0)},
		{"high risk", nil, change(model.DecisionDecrease, model.RiskHigh, 1000, 800)},
		{"unknown risk", nil, change(model.DecisionDecrease, model.RiskUnknown, 1000, 800)},
		{"no declared request", nil, change(model.DecisionIncrease, model.RiskLow, 0, 200)},
		{"above limit", func(w *model.Workload) { w.Containers[0].Declared.CPULimit = &limit },
			change(model.DecisionIncrease, model.RiskLow, 1000, 1200)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := workload("a")
			if tc.edit != nil {
				tc.edit(&w)
			}
			if _, why := Plan(w, recommendation("a", tc.cpu, hold), opts, now); why == "" {
				t.Error("plan would have changed the workload")
			}
		})
	}
}

func TestPlanBoundsTheDecrease(t *testing.T) {
	p, why := Plan(workload("a"), recommendation("a",
		change(model.DecisionDecrease, model.RiskLow, 1000, 50), hold), opts, now)
	if why != "" {
		t.Fatal(why)
	}
	if got := p.Containers[0].CPU.Target; got != 500 {
		t.Errorf("target = %v, want the 50%% bound", got)
	}
}

// One resource being unsafe must not drag a safe change to the other with it,
// nor let the unsafe one through.
func TestPlanIsPerResource(t *testing.T) {
	p, why := Plan(workload("a"), recommendation("a",
		change(model.DecisionDecrease, model.RiskLow, 1000, 800),
		change(model.DecisionDecrease, model.RiskHigh, 1<<30, 1<<28)), opts, now)
	if why != "" {
		t.Fatal(why)
	}
	if p.Containers[0].CPU.Decision != model.DecisionDecrease {
		t.Error("the safe CPU change was dropped")
	}
	if p.Containers[0].Memory.Decision != model.DecisionNoChange {
		t.Error("the high-risk memory change survived")
	}
}

type call struct {
	name   string
	dryRun bool
}

type fakePatcher struct {
	calls []call
	fail  func(name string, dryRun bool) error
}

func (f *fakePatcher) Patch(_ context.Context, w model.Workload, _ model.WorkloadRecommendation, dryRun bool) error {
	f.calls = append(f.calls, call{w.Name, dryRun})
	if f.fail != nil {
		return f.fail(w.Name, dryRun)
	}
	return nil
}

func run(p Patcher, o Options, names ...string) []Outcome {
	c := New(p, o, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	c.now = func() time.Time { return now }
	var ws []model.Workload
	var rs []model.WorkloadRecommendation
	for _, n := range names {
		d := change(model.DecisionDecrease, model.RiskLow, 1000, 800)
		if n == "starved" {
			d = change(model.DecisionIncrease, model.RiskLow, 1000, 1500)
		}
		ws = append(ws, workload(n))
		rs = append(rs, recommendation(n, d, hold))
	}
	return c.Run(context.Background(), ws, rs)
}

func TestDryRunFailurePreventsTheWrite(t *testing.T) {
	p := &fakePatcher{fail: func(_ string, dry bool) error {
		if dry {
			return errors.New("denied by quota")
		}
		return nil
	}}
	out := run(p, opts, "a")
	if len(p.calls) != 1 || !p.calls[0].dryRun {
		t.Errorf("calls = %v, want only the dry run", p.calls)
	}
	if out[0].Result != resultFailed {
		t.Errorf("result = %s", out[0].Result)
	}
}

func TestConflictIsSkippedNotFailed(t *testing.T) {
	p := &fakePatcher{fail: func(string, bool) error { return ErrConflict }}
	if out := run(p, opts, "a"); out[0].Result != resultSkipped {
		t.Errorf("result = %s", out[0].Result)
	}
}

func TestBudgetFavoursIncreases(t *testing.T) {
	p := &fakePatcher{}
	o := opts
	o.MaxPerCycle = 1
	run(p, o, "a", "b", "starved")
	if len(p.calls) != 2 || p.calls[1] != (call{"starved", false}) {
		t.Errorf("calls = %v, want only the starved workload changed", p.calls)
	}
}

// Every change restarts the pods and starts a cooldown. Changing memory while CPU is
// one sample short of a decision would cost a second restart a day later.
func TestPlanWaitsUntilEveryResourceIsDecided(t *testing.T) {
	ready := change(model.DecisionDecrease, model.RiskLow, 1000, 800)
	pending := change(model.DecisionInsufficientData, model.RiskUnknown, 1<<30, 0)
	if _, why := Plan(workload("a"), recommendation("a", ready, pending), opts, now); why == "" {
		t.Error("changed the workload before memory had enough data")
	}
}

// The audit log is what someone reads to undo a change, so it must state the requests
// in force afterwards, not a placeholder for the resource that was left alone.
func TestAuditLogRecordsUnchangedResources(t *testing.T) {
	var log bytes.Buffer
	c := New(&fakePatcher{}, opts, slog.New(slog.NewJSONHandler(&log, nil)), nil)
	c.now = func() time.Time { return now }
	blocked := change(model.DecisionBlocked, model.RiskHigh, 1<<30, 0)
	c.Run(context.Background(), []model.Workload{workload("a")},
		[]model.WorkloadRecommendation{recommendation("a", change(model.DecisionDecrease, model.RiskLow, 1000, 800), blocked)})
	if !strings.Contains(log.String(), `"memory_bytes_after":1073741824`) || !strings.Contains(log.String(), `"cpu_milli_after":800`) {
		t.Errorf("audit log: %s", log.String())
	}
}
