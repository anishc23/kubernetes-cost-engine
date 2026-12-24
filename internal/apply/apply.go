// Package apply decides which recommendations may be written to the cluster, and
// drives the writes.
//
// The engine answers "what size does the evidence support?". This package answers
// a different question: "is it acceptable to do that now, unattended?". The rules
// live apart from the engine so that experiments measure recommendations rather
// than rollout policy, and apart from the Kubernetes client so that they are
// testable without a cluster.
package apply

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"time"

	"github.com/anishc23/k8s-cost-optimizer/internal/metrics"
	"github.com/anishc23/k8s-cost-optimizer/internal/model"
)

// OptInLabel must be set to OptInValue on a workload before it is ever patched.
// Cluster-wide permission to write is not consent for any particular workload.
const (
	OptInLabel = "cost-optimizer.io/apply"
	OptInValue = "enabled"
)

// ErrConflict reports that the workload changed after it was analysed.
var ErrConflict = errors.New("workload changed since it was analysed")

// Patcher writes one workload's requests. With dryRun set the API server
// validates and admits the change without persisting it.
type Patcher interface {
	Patch(ctx context.Context, w model.Workload, rec model.WorkloadRecommendation, dryRun bool) error
}

// Options bounds what one cycle may do.
type Options struct {
	// MaxDecreaseFraction is the largest reduction made to a request in one step.
	MaxDecreaseFraction float64
	// MaxPerCycle limits how many workloads are changed per analysis cycle, which
	// bounds the damage a systematically wrong recommendation can do before
	// anyone notices.
	MaxPerCycle int
	// Cooldown is the minimum time between changes to one workload. It should
	// cover enough history for the next recommendation to reflect the last change.
	Cooldown time.Duration
}

// Outcome is the audit record for one workload.
type Outcome struct {
	Workload string `json:"workload"`
	// Result is applied, skipped or failed.
	Result string `json:"result"`
	Reason string `json:"reason,omitempty"`
}

const (
	resultApplied = "applied"
	resultSkipped = "skipped"
	resultFailed  = "failed"
)

// Controller applies recommendations within Options.
type Controller struct {
	patcher Patcher
	opts    Options
	log     *slog.Logger
	metrics *metrics.Metrics
	now     func() time.Time
}

// New builds a controller.
func New(p Patcher, opts Options, log *slog.Logger, m *metrics.Metrics) *Controller {
	return &Controller{patcher: p, opts: opts, log: log, metrics: m, now: time.Now}
}

// Plan returns the changes to make to one workload, or the reason for making
// none. It is a pure function of its arguments.
func Plan(w model.Workload, rec model.WorkloadRecommendation, opts Options, now time.Time) (model.WorkloadRecommendation, string) {
	if w.Labels[OptInLabel] != OptInValue {
		return rec, "workload has not opted in"
	}
	if w.LastApplied != nil && now.Sub(*w.LastApplied) < opts.Cooldown {
		return rec, "in cooldown since the last applied change"
	}
	// A change restarts the pods and starts the cooldown, so it waits until every
	// resource has been decided instead of changing one now and another a day later.
	for _, c := range rec.Containers {
		if c.CPU.Decision == model.DecisionInsufficientData || c.Memory.Decision == model.DecisionInsufficientData {
			return rec, "waiting for enough data on every resource"
		}
	}
	declared := map[string]model.ResourceRequests{}
	for _, c := range w.Containers {
		declared[c.Name] = c.Declared
	}

	planned := rec
	planned.Containers = nil
	reason := "no actionable recommendation"
	for _, c := range rec.Containers {
		d := declared[c.Container]
		var cpuLimit, memLimit float64
		if d.CPULimit != nil {
			cpuLimit = float64(*d.CPULimit)
		}
		if d.MemoryLimit != nil {
			memLimit = float64(*d.MemoryLimit)
		}
		var why string
		if c.CPU, why = planResource(c.CPU, cpuLimit, opts); why != "" {
			reason = why
		}
		if c.Memory, why = planResource(c.Memory, memLimit, opts); why != "" {
			reason = why
		}
		if actionable(c.CPU) || actionable(c.Memory) {
			planned.Containers = append(planned.Containers, c)
		}
	}
	if len(planned.Containers) == 0 {
		return rec, reason
	}
	return planned, ""
}

// planResource returns the recommendation as it may be applied. A resource that
// may not be changed comes back as NO_CHANGE with the reason.
func planResource(r model.ResourceRecommendation, limit float64, opts Options) (model.ResourceRecommendation, string) {
	if !actionable(r) {
		return r, ""
	}
	hold := func(why string) (model.ResourceRecommendation, string) {
		r.Decision = model.DecisionNoChange
		r.Target = r.Current
		return r, why
	}
	if r.Risk == model.RiskHigh || r.Risk == model.RiskUnknown {
		return hold(fmt.Sprintf("%s change is %s risk", r.Resource, r.Risk))
	}
	if r.Current <= 0 {
		// Nothing was declared, so there is no baseline to bound the change
		// against. Adding a first request is a scheduling decision for a person.
		return hold(fmt.Sprintf("%s has no declared request", r.Resource))
	}
	if limit > 0 && r.Target > limit {
		// The API server rejects a request above its limit, and raising limits is
		// out of scope by design.
		return hold(fmt.Sprintf("%s target exceeds the container's limit", r.Resource))
	}
	if r.Decision == model.DecisionDecrease {
		r.Target = math.Max(r.Target, math.Ceil(r.Current*(1-opts.MaxDecreaseFraction)))
	}
	return r, ""
}

func actionable(r model.ResourceRecommendation) bool {
	return r.Decision == model.DecisionDecrease || r.Decision == model.DecisionIncrease
}

// Run applies one cycle's recommendations and returns what happened to each
// workload that opted in.
//
// Increases go first: when the per-cycle budget is short, relieving a starved
// workload matters more than trimming a comfortable one.
func (c *Controller) Run(ctx context.Context, workloads []model.Workload, recs []model.WorkloadRecommendation) []Outcome {
	byKey := make(map[string]model.Workload, len(workloads))
	for _, w := range workloads {
		byKey[string(w.Kind)+"/"+w.Key()] = w
	}
	type item struct {
		w   model.Workload
		rec model.WorkloadRecommendation
	}
	var queue []item
	var out []Outcome
	for _, r := range recs {
		w, ok := byKey[string(r.Kind)+"/"+r.Key()]
		if !ok || w.Labels[OptInLabel] != OptInValue {
			continue
		}
		planned, why := Plan(w, r, c.opts, c.now())
		if why != "" {
			out = append(out, c.record(w, r, resultSkipped, why))
			continue
		}
		queue = append(queue, item{w, planned})
	}
	sort.SliceStable(queue, func(i, j int) bool { return increases(queue[i].rec) && !increases(queue[j].rec) })

	applied := 0
	for _, it := range queue {
		if applied >= c.opts.MaxPerCycle {
			out = append(out, c.record(it.w, it.rec, resultSkipped, "per-cycle limit reached"))
			continue
		}
		// The server-side dry run exercises admission control, quota and schema
		// validation, so a change the cluster would refuse is found before any
		// pod restarts.
		err := c.patcher.Patch(ctx, it.w, it.rec, true)
		if err == nil {
			err = c.patcher.Patch(ctx, it.w, it.rec, false)
		}
		switch {
		case errors.Is(err, ErrConflict):
			out = append(out, c.record(it.w, it.rec, resultSkipped, err.Error()))
		case err != nil:
			out = append(out, c.record(it.w, it.rec, resultFailed, err.Error()))
		default:
			applied++
			out = append(out, c.record(it.w, it.rec, resultApplied, ""))
		}
	}
	return out
}

// inForce is the request after the change: the target if it was applied, otherwise the
// one that was already there.
func inForce(r model.ResourceRecommendation) float64 {
	if actionable(r) {
		return r.Target
	}
	return r.Current
}

func increases(r model.WorkloadRecommendation) bool {
	for _, c := range r.Containers {
		if c.CPU.Decision == model.DecisionIncrease || c.Memory.Decision == model.DecisionIncrease {
			return true
		}
	}
	return false
}

// record writes the audit log line. Applied changes carry the before and after
// values and the policy, which is what is needed to explain or reverse one.
func (c *Controller) record(w model.Workload, rec model.WorkloadRecommendation, result, reason string) Outcome {
	if c.metrics != nil {
		c.metrics.ApplyOutcomes.WithLabelValues(result).Inc()
	}
	key := string(w.Kind) + "/" + w.Key()
	switch result {
	case resultSkipped:
		c.log.Info("apply skipped", "workload", key, "reason", reason)
	case resultFailed:
		c.log.Error("apply failed", "workload", key, "reason", reason)
	default:
		for _, ct := range rec.Containers {
			c.log.Warn("applied recommendation",
				"workload", key, "container", ct.Container, "policy_id", rec.PolicyID,
				"cpu_milli_before", ct.CPU.Current, "cpu_milli_after", inForce(ct.CPU),
				"memory_bytes_before", ct.Memory.Current, "memory_bytes_after", inForce(ct.Memory))
		}
	}
	return Outcome{Workload: key, Result: result, Reason: reason}
}
