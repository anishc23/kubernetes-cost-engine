package tracestudy

import (
	"bytes"
	"encoding/csv"
	"math"
	"testing"

	"github.com/anishc23/k8s-cost-optimizer/internal/model"
	"github.com/anishc23/k8s-cost-optimizer/internal/trace"
)

func flat(n int, v float32) []float32 {
	s := make([]float32, n)
	for i := range s {
		s[i] = v
	}
	return s
}

func set(steps int, capped bool, cs ...*trace.Container) *trace.Set {
	return &trace.Set{Manifest: trace.Manifest{Dataset: "test", Steps: steps, UsageCapped: capped}, Containers: cs}
}

func find(t *testing.T, rows []Row, episode string, kind model.ResourceKind, fitOn string) Row {
	t.Helper()
	for _, r := range rows {
		if r.Episode == episode && r.Resource == kind && r.FitOn == fitOn {
			return r
		}
	}
	t.Fatalf("no row for %s/%s/%s", episode, kind, fitOn)
	return Row{}
}

func TestEpisodesNeverLeakTheFuture(t *testing.T) {
	for _, days := range []int{8, 14} {
		for _, e := range Episodes(days * day) {
			if e.FitFrom < 0 || e.FitFrom >= e.FitTo || e.FitTo >= e.EvalTo || e.EvalTo > days*day {
				t.Errorf("%d days: %+v", days, e)
			}
		}
	}
}

// Usage in the evaluation period must affect the need and nothing the methods
// are given.
func TestEvaluationPeriodOnlyAffectsTheNeed(t *testing.T) {
	n := 8 * day
	make1 := func(late float32) *trace.Container {
		c := &trace.Container{ID: "a", Group: "g", CPURequest: 1000, MemRequest: 1 << 30,
			CPU: flat(n, 200), CPUPeak: flat(n, 300), Mem: flat(n, 1<<28), MemPeak: flat(n, 1<<28)}
		for i := n - 2*day; i < n; i++ {
			c.CPU[i], c.MemPeak[i] = late, late*(1<<20)
		}
		return c
	}
	run := func(late float32) Row {
		rows, err := Run(set(n, false, make1(late)))
		if err != nil {
			t.Fatal(err)
		}
		return find(t, rows, "main", model.ResourceCPU, "mean")
	}
	a, b := run(200), run(700)
	if a.Default != b.Default || a.Revised != b.Revised || a.VPA != b.VPA || a.Max != b.Max {
		t.Errorf("held-out usage changed the recommendation: %+v vs %+v", a, b)
	}
	if math.Abs(a.NeedMean-0.198) > 1e-6 || math.Abs(b.NeedMean-0.693) > 1e-6 {
		t.Errorf("needs %v and %v, want 99%% of the constant usage", a.NeedMean, b.NeedMean)
	}
}

func TestCensoringIsMarkedOnlyWherePossible(t *testing.T) {
	n := 8 * day
	c := &trace.Container{ID: "a", Group: "g", CPURequest: 1000, MemRequest: 1 << 30,
		CPU: flat(n, 200), CPUPeak: flat(n, 200), Mem: flat(n, 1<<30), MemPeak: flat(n, 1<<30)}
	for _, capped := range []bool{true, false} {
		rows, err := Run(set(n, capped, c))
		if err != nil {
			t.Fatal(err)
		}
		if r := find(t, rows, "main", model.ResourceMemory, "peak"); r.EvalCensored != capped || r.FitCensored != capped {
			t.Errorf("capped=%v: %+v", capped, r)
		}
		if find(t, rows, "main", model.ResourceCPU, "mean").EvalCensored {
			t.Error("CPU never reached its cap")
		}
	}
}

func TestReplicaAggregates(t *testing.T) {
	n := 8 * day
	var cs []*trace.Container
	for i, v := range []float32{100, 200, 600} {
		cs = append(cs, &trace.Container{ID: string(rune('a' + i)), Group: "g", Rank: i, CPURequest: 1000, MemRequest: 1000,
			CPU: flat(n, v), CPUPeak: flat(n, v), Mem: flat(n, v), MemPeak: flat(n, v)})
	}
	rows := Replicas(set(n, false, cs...))
	if len(rows) != 2 {
		t.Fatalf("%d rows", len(rows))
	}
	r := rows[1]
	if math.Abs(r.Sum-0.9) > 1e-9 || math.Abs(r.Average-0.3) > 1e-9 || r.Envelope != 0.6 || r.Need != 0.6 {
		t.Errorf("%+v", r)
	}
	var b bytes.Buffer
	if err := WriteReplicaCSV(&b, rows); err != nil || bytes.Count(b.Bytes(), []byte("\n")) != 3 {
		t.Errorf("csv: %v\n%s", err, b.String())
	}
	cs[1].CPURequest = 2000
	if len(Replicas(set(n, false, cs...))) != 0 {
		t.Error("containers of different sizes do not share a request")
	}
}

func TestScoreBoundaries(t *testing.T) {
	if s := Score(0, Floor/2); s != 0 {
		t.Errorf("a need below the floor requires no margin, got %v", s)
	}
	if s := Score(0, 0.5); !math.IsInf(s, 1) {
		t.Errorf("no margin rescues a zero statistic, got %v", s)
	}
	if s := Score(0.2, 0.5); s != 2.5 {
		t.Errorf("score = %v", s)
	}
}

// population builds containers whose held-out CPU need exceeds their fitted
// maximum by a different factor each.
func population(n int) *trace.Set {
	steps := 8 * day
	var cs []*trace.Container
	for i := range n {
		c := &trace.Container{ID: string(rune('A' + i)), Group: string(rune('A' + i)), CPURequest: 48000, MemRequest: trace.MachineBytes("alibaba-2018") / 4,
			CPU: flat(steps, 4800), CPUPeak: flat(steps, 4800), Mem: flat(steps, float32(trace.MachineBytes("alibaba-2018")/16)), MemPeak: flat(steps, float32(trace.MachineBytes("alibaba-2018")/16))}
		for k := steps - 2*day; k < steps; k++ {
			c.CPU[k] *= 1 + float32(i)/10
		}
		cs = append(cs, c)
	}
	s := set(steps, false, cs...)
	s.Manifest.Dataset = "alibaba-2018"
	return s
}

func TestMarginsUseTheRequestedCalibrationSet(t *testing.T) {
	rows, err := Run(population(20))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range Margins(rows) {
		if m.Resource != model.ResourceCPU || m.Base != "max" || m.Half != -1 || m.Episode != "main" {
			continue
		}
		switch {
		case m.Alpha == 0.01 && m.Margin != nil:
			t.Error("20 services cannot support a 1% target")
		case m.Alpha == 0.10:
			// ceil(21 x 0.9) = 19th of the factors 1.0 to 2.9, less the 1% of work
			// that may go unserved.
			if m.N != 20 || m.Margin == nil || math.Abs(*m.Margin-2.8*0.99) > 1e-3 {
				t.Errorf("10%% margin: %+v", m)
			}
		}
	}
}

func TestPackingCountsMachines(t *testing.T) {
	set := population(8)
	rows, err := Run(set)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]PackingResult{}
	for _, r := range Packing(set, rows) {
		got[r.Policy] = r
	}
	// Eight containers of half a machine's CPU; each needs a tenth of that.
	if d := got["declared"]; d.Machines != 4 || d.CPU != 1 {
		t.Errorf("declared: %+v", d)
	}
	if r := got["revised default"]; r.Machines != 1 || math.Abs(r.CPU-0.11) > 1e-6 {
		t.Errorf("revised: %+v", r)
	}
}

func TestCSVHasOneFieldPerColumn(t *testing.T) {
	rows, err := Run(population(1))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := WriteCSV(&b, rows); err != nil {
		t.Fatal(err)
	}
	records, err := csv.NewReader(&b).ReadAll() // rejects rows of differing length
	if err != nil || len(records) != len(rows)+1 {
		t.Errorf("%d records for %d rows: %v", len(records), len(rows), err)
	}
}

// The verdicts in research/external_validation.md refer to this policy.
func TestProtocolPolicyIsFrozen(t *testing.T) {
	p := ProtocolPolicy()
	if p.CPUStrategy != "p99" || p.CPUSafetyFactor != 1.25 || p.MaxCPUBurstiness != 20 || p.MemoryStrategy != "max" || p.MemorySafetyFactor != 1.25 {
		t.Errorf("%+v", p)
	}
}
