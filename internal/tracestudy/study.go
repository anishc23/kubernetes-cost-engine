// Package tracestudy evaluates right-sizing methods on production traces.
//
// It differs from internal/experiment in what it can know. The simulator scores a
// recommendation against the demand it generated. A trace holds usage, which is
// demand only where nothing capped it, so results here are bounds:
//
//   - A request below what was actually used on the held-out period is a certain
//     failure.
//   - A request that covers everything observed is a success, unless the observed
//     series was itself pressed against a cap. Then the true demand is unknown and
//     the row is marked censored instead of being counted as either.
//
// The package reports, for each container, the statistics the engine saw and the
// request the held-out period turned out to need. Every method is then a rule for
// computing a request from the former, judged against the latter.
package tracestudy

import (
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"runtime"
	"strconv"
	"sync"
	"time"

	"github.com/anishc23/k8s-cost-optimizer/internal/baseline"
	"github.com/anishc23/k8s-cost-optimizer/internal/calibrate"
	"github.com/anishc23/k8s-cost-optimizer/internal/model"
	"github.com/anishc23/k8s-cost-optimizer/internal/recommender"
	"github.com/anishc23/k8s-cost-optimizer/internal/stats"
	"github.com/anishc23/k8s-cost-optimizer/internal/trace"
)

// MaxUnserved is the CPU half of the project's feasibility constraint: at most 1%
// of demanded work may go unserved.
const MaxUnserved = 0.01

// capTolerance is how close to its cap a series counts as touching it. Alibaba
// reports whole percentages, so 100% means anything from 99.5% up.
const capTolerance = 0.995

// Episode is one fit-then-evaluate split, in steps from the start of the trace.
type Episode struct {
	Name           string
	FitFrom, FitTo int
	EvalTo         int
	// Sensitivity episodes are run on the primary series only.
	PrimaryOnly bool
}

const day = int(24 * time.Hour / trace.Step)

// Episodes returns the splits for a trace of the given length.
//
// "main" ends at the end of the trace and holds out two days after fitting on
// four. "prior" is an earlier split used to calibrate margins on the past, which
// is the only thing a deployed system could do.
func Episodes(steps int) []Episode {
	end := steps
	eps := []Episode{
		{Name: "main", FitFrom: end - 6*day, FitTo: end - 2*day, EvalTo: end},
		{Name: "prior", FitFrom: 0, FitTo: 4 * day, EvalTo: 6 * day},
	}
	for _, w := range []struct {
		name  string
		steps int
	}{{"window-6h", day / 4}, {"window-1d", day}, {"window-2d", 2 * day}, {"window-6d", 6 * day}, {"window-12d", 12 * day}} {
		if from := end - 2*day - w.steps; from >= 0 {
			eps = append(eps, Episode{Name: w.name, FitFrom: from, FitTo: end - 2*day, EvalTo: end, PrimaryOnly: true})
		}
	}
	if steps >= 14*day {
		for _, h := range []int{1, 4, 10} {
			eps = append(eps, Episode{Name: fmt.Sprintf("horizon-%dd", h), FitFrom: 0, FitTo: 4 * day, EvalTo: (4 + h) * day, PrimaryOnly: true})
		}
	}
	return eps
}

// Row is the outcome for one container, resource and episode. Every quantity is a
// fraction of the declared request, which makes containers of different sizes
// comparable and the nominal units irrelevant.
type Row struct {
	Dataset, ID, Group, Stratum string
	Half                        int
	Episode                     string
	Resource                    model.ResourceKind
	// FitOn is the series the statistics were computed from: "mean" or "peak"
	// within each step.
	FitOn string
	// Request is the declared request in nominal units, for weighting.
	Request float64

	Mean, StdDev, P50, P90, P95, P99, Max float64

	// NeedMean and NeedPeak are the smallest feasible requests on the held-out
	// period judged by step means and by the peaks within steps.
	NeedMean, NeedPeak float64
	// FitCensored and EvalCensored mark series that touched the cap.
	FitCensored, EvalCensored bool

	// Default is what the policy shipped when the protocol was written, gates
	// included, would leave deployed. Revised is the same for the policy shipped
	// now, which was chosen using half 0 of the services.
	Default, Revised float64
	DefaultDecision  model.Decision
	VPA              float64
	// Fractions of CPU work left unserved, for CPU rows.
	UnservedDefault, UnservedRevised, UnservedVPA float64
}

// ProtocolPolicy is the default policy the pre-registered hypotheses refer to. It
// is spelled out here so that later changes to the default do not change what the
// study tested.
func ProtocolPolicy() recommender.Policy {
	p := recommender.DefaultPolicy()
	p.CPUStrategy, p.CPUSafetyFactor = "p99", 1.25
	p.MemoryStrategy, p.MemorySafetyFactor = "max", 1.25
	p.MaxCPUBurstiness = 20
	return p
}

// policies are the engines evaluated on one length of history.
type policies struct{ protocol, revised *recommender.Engine }

func newPolicies(window time.Duration) (policies, error) {
	build := func(p recommender.Policy) (*recommender.Engine, error) {
		p.ObservationWindow = window
		// Rounding and floors are absolute quantities and the traces are
		// normalised.
		p.Rounding = false
		p.CPUFloorMilli, p.MemoryFloorBytes = 0, 0
		return recommender.NewEngine(p)
	}
	protocol, err := build(ProtocolPolicy())
	if err != nil {
		return policies{}, err
	}
	revised, err := build(recommender.DefaultPolicy())
	return policies{protocol, revised}, err
}

// Run evaluates every container of rank 0, so that each service counts once.
func Run(set *trace.Set) ([]Row, error) {
	engines := map[int]policies{}
	eps := Episodes(set.Manifest.Steps)
	for _, e := range eps {
		p, err := newPolicies(time.Duration(e.FitTo-e.FitFrom) * trace.Step)
		if err != nil {
			return nil, err
		}
		engines[e.FitTo-e.FitFrom] = p
	}

	var cs []*trace.Container
	for _, c := range set.Containers {
		if c.Rank == 0 {
			cs = append(cs, c)
		}
	}
	out := make([][]Row, len(cs))
	forEach(len(cs), func(i int) {
		for _, e := range eps {
			out[i] = append(out[i], evaluate(set, cs[i], e, engines[e.FitTo-e.FitFrom])...)
		}
	})
	var rows []Row
	for _, r := range out {
		rows = append(rows, r...)
	}
	return rows, nil
}

func forEach(n int, fn func(i int)) {
	var wg sync.WaitGroup
	next := make(chan int)
	for range max(1, runtime.NumCPU()-2) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				fn(i)
			}
		}()
	}
	for i := range n {
		next <- i
	}
	close(next)
	wg.Wait()
}

var epoch = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

// series extracts [from, to) without its gaps.
func series(kind model.ResourceKind, v []float32, from, to int) model.Series {
	s := model.Series{Resource: kind, Step: trace.Step, Samples: make([]model.Sample, 0, to-from)}
	for i := from; i < to; i++ {
		if v[i] == v[i] {
			s.Samples = append(s.Samples, model.Sample{Timestamp: epoch.Add(time.Duration(i) * trace.Step), Value: float64(v[i])})
		}
	}
	return s
}

func evaluate(set *trace.Set, c *trace.Container, e Episode, eng policies) []Row {
	type input struct {
		fitOn    string
		cpu, mem []float32
	}
	var rows []Row
	for _, in := range []input{{"mean", c.CPU, c.Mem}, {"peak", c.CPUPeak, c.MemPeak}} {
		cpuFit := series(model.ResourceCPU, in.cpu, e.FitFrom, e.FitTo)
		memFit := series(model.ResourceMemory, in.mem, e.FitFrom, e.FitTo)
		w := model.Workload{
			Name: c.ID, Kind: model.KindSynthetic, Replicas: 1,
			Containers: []model.Container{{
				Name:     "c",
				Declared: model.ResourceRequests{CPURequest: model.Millicores(c.CPURequest), MemoryRequest: model.Bytes(c.MemRequest)},
				CPU:      cpuFit, Memory: memFit,
			}},
			// Neither trace links OOM kills to containers, so the engine is told
			// that none were seen.
			Evidence: map[string]model.RestartEvidence{"c": {}},
		}
		old, revised := eng.protocol.Recommend(w).Containers[0], eng.revised.Recommend(w).Containers[0]
		vpa := baseline.NewVPA()
		for _, s := range cpuFit.Samples {
			vpa.AddCPU(s.Timestamp, s.Value)
		}
		for _, s := range memFit.Samples {
			vpa.AddMemory(s.Timestamp, s.Value)
		}
		vpaCPU, vpaMem := vpa.Target()

		// The primary analysis fits CPU on step means, which is what rate()
		// yields, and memory on step peaks, since a gauge scraped every minute
		// sees most of them.
		if in.fitOn == "mean" || !e.PrimaryOnly {
			rows = append(rows, row(set, c, e, in.fitOn, cpuFit, c.CPU, c.CPUPeak, c.CPURequest, old.CPU, revised.CPU, vpaCPU))
		}
		if in.fitOn == "peak" || !e.PrimaryOnly {
			rows = append(rows, row(set, c, e, in.fitOn, memFit, c.Mem, c.MemPeak, c.MemRequest, old.Memory, revised.Memory, vpaMem))
		}
	}
	return rows
}

func row(
	set *trace.Set, c *trace.Container, e Episode, fitOn string, fit model.Series,
	means, peaks []float32, request float64, old, revised model.ResourceRecommendation, vpa float64,
) Row {
	st := stats.Summarize(fit.Values(), fit.Duration(), stats.LinearInterpolation)
	evalMean := series(fit.Resource, means, e.FitTo, e.EvalTo).Values()
	evalPeak := series(fit.Resource, peaks, e.FitTo, e.EvalTo).Values()
	r := Row{
		Dataset: set.Manifest.Dataset, ID: c.ID, Group: c.Group, Stratum: c.Stratum, Half: trace.Half(c.Group),
		Episode: e.Name, Resource: fit.Resource, FitOn: fitOn, Request: request,
		Mean: st.Mean / request, StdDev: st.StdDev / request, P50: st.P50 / request, P90: st.P90 / request,
		P95: st.P95 / request, P99: st.P99 / request, Max: st.Max / request,
		VPA: vpa / request, DefaultDecision: old.Decision,
		Default: deployed(old) / request, Revised: deployed(revised) / request,
	}
	if fit.Resource == model.ResourceCPU {
		r.NeedMean = calibrate.CPUNeed(evalMean, MaxUnserved) / request
		r.NeedPeak = calibrate.CPUNeed(evalPeak, MaxUnserved) / request
		r.UnservedDefault = unserved(evalMean, r.Default*request)
		r.UnservedRevised = unserved(evalMean, r.Revised*request)
		r.UnservedVPA = unserved(evalMean, vpa)
	} else {
		r.NeedMean = calibrate.MemoryNeed(evalMean) / request
		r.NeedPeak = calibrate.MemoryNeed(evalPeak) / request
	}
	if set.Manifest.UsageCapped {
		r.FitCensored = st.Max >= capTolerance*request
		r.EvalCensored = stats.Max(evalPeak) >= capTolerance*request
	}
	return r
}

// deployed is the request left in force: the declared one if nothing was proposed.
func deployed(r model.ResourceRecommendation) float64 {
	if r.Decision == model.DecisionInsufficientData {
		return r.Current
	}
	return r.Target
}

func unserved(usage []float64, request float64) float64 {
	over, total := 0.0, 0.0
	for _, v := range usage {
		over += math.Max(0, v-request)
		total += v
	}
	if total == 0 {
		return 0
	}
	return over / total
}

// WriteCSV writes rows with four significant digits, which is finer than either
// trace's own resolution.
func WriteCSV(w io.Writer, rows []Row) error {
	cw := csv.NewWriter(w)
	if err := cw.Write([]string{
		"dataset", "id", "group", "stratum", "half", "episode", "resource", "fit_on", "request",
		"mean", "stddev", "p50", "p90", "p95", "p99", "max", "need_mean", "need_peak", "fit_censored", "eval_censored",
		"default", "default_decision", "revised", "vpa", "unserved_default", "unserved_revised", "unserved_vpa",
	}); err != nil {
		return err
	}
	f := func(v float64) string { return strconv.FormatFloat(v, 'g', 4, 64) }
	b := func(v bool) string {
		if v {
			return "1"
		}
		return "0"
	}
	for _, r := range rows {
		if err := cw.Write([]string{
			r.Dataset, r.ID, r.Group, r.Stratum, strconv.Itoa(r.Half), r.Episode, string(r.Resource), r.FitOn, f(r.Request),
			f(r.Mean), f(r.StdDev), f(r.P50), f(r.P90), f(r.P95), f(r.P99), f(r.Max), f(r.NeedMean), f(r.NeedPeak), b(r.FitCensored), b(r.EvalCensored),
			f(r.Default), string(r.DefaultDecision), f(r.Revised), f(r.VPA), f(r.UnservedDefault), f(r.UnservedRevised), f(r.UnservedVPA),
		}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
