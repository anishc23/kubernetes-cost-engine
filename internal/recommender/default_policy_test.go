package recommender

import (
	"testing"
	"time"

	"github.com/anishc23/k8s-cost-optimizer/internal/model"
)

// The shipped default is an experimental result, not a preference. These tests
// pin the properties the experiments established, so that a future change to the
// default has to confront the evidence rather than silently discard it. Each
// assertion names the finding it encodes; see research/results.md.
func TestDefaultPolicyEncodesExperimentalFindings(t *testing.T) {
	p := DefaultPolicy()

	// Finding: at an equal failure rate the observed maximum reserved less than
	// any percentile, on both production traces. p95 and p99 were each the
	// default once and were each refuted.
	if p.CPUStrategy != "max" {
		t.Errorf("default CPU strategy = %q; on held-out services of both traces the maximum was cheaper "+
			"than any percentile at the same reliability. Changing this requires new evidence.",
			p.CPUStrategy)
	}
	// Finding: with no margin the maximum was already too small for 5% of
	// Alibaba's services.
	if p.CPUSafetyFactor < 1.1 {
		t.Errorf("default CPU safety factor = %.2f; below 1.1 the failure rate on Alibaba's trace exceeds 5%%",
			p.CPUSafetyFactor)
	}

	// Finding: memory p95 plateaus below full survival at any margin, because on
	// bursty-memory its p95 is a small fraction of the peak. Only max reached
	// full survival.
	if p.MemoryStrategy != "max" {
		t.Errorf("default memory strategy = %q; only max reached full survival across classes, "+
			"and p95 did not even at a 2.0x margin", p.MemoryStrategy)
	}

	// Finding: max x1.0 survived only 47% of conditions, because the maximum
	// observed in the fitting window is not an upper bound on the next period.
	// Full survival required a margin of at least 1.2.
	if p.MemorySafetyFactor < 1.2 {
		t.Errorf("default memory safety factor = %.2f; the observed maximum alone survived only 47%% "+
			"of conditions out of sample, and full survival required at least 1.2x", p.MemorySafetyFactor)
	}

	// Mutation must never be implied by the policy itself, and OOM protection
	// must be on: both are safety stances, not tuning.
	if !p.OOMProtection || !p.OOMRequireEvidence {
		t.Error("OOM protection and its require-evidence mode must be enabled by default")
	}

	if err := p.Validate(NewRegistry(p.PercentileMethod)); err != nil {
		t.Errorf("the shipped default must be a valid policy: %v", err)
	}
}

// The workload that defeats percentiles: a rare, tall CPU peak. The default must
// never recommend less than a peak it has seen.
func TestDefaultPolicyCoversEveryObservedPeak(t *testing.T) {
	p := DefaultPolicy()
	p.MinSamples = 20
	p.MinDuration = 10 * time.Minute
	e, err := NewEngine(p)
	if err != nil {
		t.Fatal(err)
	}
	vals := append(repeat(50, 199), 3000)
	cpu := series(model.ResourceCPU, 30*time.Second, vals...)
	mem := series(model.ResourceMemory, 30*time.Second, repeat(300e6, 200)...)
	ev := model.RestartEvidence{}
	for _, declared := range []model.Millicores{3000, 10000} {
		c := e.Recommend(workload(cpu, mem, declared, 4e9, &ev)).Containers[0]
		if c.CPU.Target < 3000 {
			t.Errorf("declared %s: target %.0fm is below the observed peak of 3000m (%s)",
				declared, c.CPU.Target, c.CPU.Reason)
		}
	}
}

// And it must still act on the ordinary case, or a conservative default would
// simply be a broken one.
func TestDefaultPolicyStillReducesStableWorkloads(t *testing.T) {
	p := DefaultPolicy()
	p.MinSamples = 20
	p.MinDuration = 10 * time.Minute
	e, err := NewEngine(p)
	if err != nil {
		t.Fatal(err)
	}
	cpu := series(model.ResourceCPU, 30*time.Second, repeat(200, 200)...)
	mem := series(model.ResourceMemory, 30*time.Second, repeat(300e6, 200)...)
	ev := model.RestartEvidence{}
	rec := e.Recommend(workload(cpu, mem, 2000, 4e9, &ev))
	c := rec.Containers[0]
	if c.CPU.Decision != model.DecisionDecrease {
		t.Errorf("CPU decision on a stable over-provisioned workload = %s, want DECREASE (reason: %s)",
			c.CPU.Decision, c.CPU.Reason)
	}
	if c.Memory.Decision != model.DecisionDecrease {
		t.Errorf("memory decision = %s, want DECREASE", c.Memory.Decision)
	}
	// The CPU target must clear the observed maximum with its margin, since the
	// default is based on that maximum.
	if c.CPU.Target < c.CPU.Stats.Max {
		t.Errorf("CPU target %v should exceed the observed max %v",
			c.CPU.Target, c.CPU.Stats.Max)
	}
}
