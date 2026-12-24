package tracestudy

import (
	"encoding/csv"
	"io"
	"math"
	"sort"
	"strconv"
	"time"

	"github.com/anishc23/k8s-cost-optimizer/internal/baseline"
	"github.com/anishc23/k8s-cost-optimizer/internal/calibrate"
	"github.com/anishc23/k8s-cost-optimizer/internal/model"
	"github.com/anishc23/k8s-cost-optimizer/internal/recommender"
	"github.com/anishc23/k8s-cost-optimizer/internal/stats"
	"github.com/anishc23/k8s-cost-optimizer/internal/trace"
)

// Parameters of the drift study, fixed in research/drift_protocol.md.
const (
	driftHistory   = 4 // days a policy fits on
	driftTarget    = 0.05
	driftGamma     = 0.05
	shiftThreshold = 1.2
	shiftLimit     = 2.0
	minChange      = 0.10
)

// DriftRow is one policy's performance over all services and days.
type DriftRow struct {
	Dataset  string
	Resource model.ResourceKind
	Policy   string
	// Margin is the fixed margin, or the average one for calibrated policies.
	Margin             float64
	ServiceDays        int
	FailLow, FailHigh  float64
	Reserved           float64 // relative to declared
	ChangeRate         float64 // share of service-days with a new request
	MedianAbsLog2Ratio float64 // size of those changes
}

// daySeries is one service's usage of one resource, split into days.
type daySeries struct {
	request float64
	values  [][]float64 // by day
	times   [][]time.Time
	max     []float64
	mean    []float64
	need    []float64
	capped  []bool
}

func newDaySeries(set *trace.Set, kind model.ResourceKind, v, peaks []float32, request float64) daySeries {
	d := daySeries{request: request}
	for from := 0; from+day <= set.Manifest.Steps; from += day {
		s := series(kind, v, from, from+day)
		vals := s.Values()
		var ts []time.Time
		for _, x := range s.Samples {
			ts = append(ts, x.Timestamp)
		}
		need := calibrate.MemoryNeed(vals)
		if kind == model.ResourceCPU {
			need = calibrate.CPUNeed(vals, MaxUnserved)
		}
		d.values, d.times = append(d.values, vals), append(d.times, ts)
		d.max, d.mean, d.need = append(d.max, stats.Max(vals)), append(d.mean, stats.Mean(vals)), append(d.need, need)
		top := stats.Max(series(kind, peaks, from, from+day).Values())
		d.capped = append(d.capped, set.Manifest.UsageCapped && top >= capTolerance*request)
	}
	return d
}

// recentMax is the maximum over the history available at the start of a day.
func (d *daySeries) recentMax(at int) float64 { return stats.Max(d.max[at-driftHistory : at]) }

// shift is the change-point rule: how much the last day's mean exceeds the mean of
// the days before it.
func (d *daySeries) shift(at int) float64 {
	before := stats.Mean(d.mean[at-driftHistory : at-1])
	if before <= 0 {
		return 1
	}
	if r := d.mean[at-1] / before; r > shiftThreshold {
		return math.Min(r, shiftLimit)
	}
	return 1
}

// Drift replays every policy day by day.
func Drift(set *trace.Set) []DriftRow {
	defaults := recommender.DefaultPolicy()
	var out []DriftRow
	for _, kind := range []model.ResourceKind{model.ResourceCPU, model.ResourceMemory} {
		shipped := defaults.CPUSafetyFactor
		if kind == model.ResourceMemory {
			shipped = defaults.MemorySafetyFactor
		}
		var services []daySeries
		for _, c := range set.Containers {
			if c.Rank != 0 {
				continue
			}
			if kind == model.ResourceCPU {
				services = append(services, newDaySeries(set, kind, c.CPU, c.CPUPeak, c.CPURequest))
			} else {
				services = append(services, newDaySeries(set, kind, c.MemPeak, c.MemPeak, c.MemRequest))
			}
		}
		days := set.Manifest.Steps / day

		fixed := func(name string, margin float64, target func(d *daySeries, at int) float64) {
			row := replay(services, days, func(int) float64 { return margin }, target, nil)
			row.Policy = name
			out = append(out, annotate(row, set, kind))
		}
		recent := func(d *daySeries, at int) float64 { return d.recentMax(at) }
		fixed("static", shipped, func(d *daySeries, _ int) float64 { return d.recentMax(driftHistory) })
		fixed("daily", shipped, recent)
		fixed("shift-aware", shipped, func(d *daySeries, at int) float64 { return d.recentMax(at) * d.shift(at) })
		for m := 1.0; m <= 2.001; m += 0.05 {
			fixed("daily, margin sweep", math.Round(m*100)/100, recent)
		}

		targets := vpaTargets(services, days, kind)
		index := map[*daySeries]int{}
		for i := range services {
			index[&services[i]] = i
		}
		fixed("VPA", 1, func(d *daySeries, at int) float64 { return targets[index[d]][at] })

		for _, gamma := range []float64{0, driftGamma} {
			alpha := driftTarget
			row := replay(services, days, func(at int) float64 {
				// Yesterday, judged against the history that preceded it. The first
				// day has only the days before it to learn from.
				scores := make([]float64, 0, len(services))
				for i := range services {
					d := &services[i]
					past := stats.Max(d.max[max(0, at-1-driftHistory) : at-1])
					scores = append(scores, Score(past/d.request, d.need[at-1]/d.request))
				}
				m, ok := calibrate.Margin(scores, math.Min(math.Max(alpha, 0.001), 0.5))
				if !ok || math.IsInf(m, 1) {
					return shipped
				}
				return m
			}, recent, func(failed float64) { alpha += gamma * (driftTarget - failed) })
			row.Policy = "conformal"
			if gamma > 0 {
				row.Policy = "adaptive conformal"
			}
			out = append(out, annotate(row, set, kind))
		}
	}
	return out
}

func annotate(r DriftRow, set *trace.Set, kind model.ResourceKind) DriftRow {
	r.Dataset, r.Resource = set.Manifest.Dataset, kind
	return r
}

// replay moves through the days. margin is asked once per day, before the day is
// seen; target supplies the statistic; observe, if set, learns the day's failures.
func replay(services []daySeries, days int, margin func(at int) float64, target func(*daySeries, int) float64, observe func(failed float64)) DriftRow {
	current := make([]float64, len(services))
	var row DriftRow
	var failed, unresolved, changes, opportunities int
	var reserved, declared, margins float64
	var sizes []float64
	for at := driftHistory; at < days; at++ {
		m := margin(at)
		margins += m
		today := 0
		for i := range services {
			d := &services[i]
			next := math.Max(target(d, at)*m, Floor*d.request)
			switch {
			case at == driftHistory:
				current[i] = next
			case math.Abs(next-current[i]) >= minChange*current[i]:
				sizes = append(sizes, math.Abs(math.Log2(next/current[i])))
				current[i] = next
				changes++
			}
			if at > driftHistory {
				opportunities++
			}
			if d.need[at] > current[i]*1.001 {
				today++
			} else if d.capped[at] {
				unresolved++
			}
			reserved += current[i]
			declared += d.request
			row.ServiceDays++
		}
		failed += today
		if observe != nil {
			observe(float64(today) / float64(len(services)))
		}
	}
	row.Margin = margins / float64(days-driftHistory)
	row.FailLow = float64(failed) / float64(row.ServiceDays)
	row.FailHigh = float64(failed+unresolved) / float64(row.ServiceDays)
	row.Reserved = reserved / declared
	if opportunities > 0 {
		row.ChangeRate = float64(changes) / float64(opportunities)
	}
	sort.Float64s(sizes)
	row.MedianAbsLog2Ratio = stats.Median(sizes)
	return row
}

// vpaTargets runs VPA forward once per service, reading its target each morning.
func vpaTargets(services []daySeries, days int, kind model.ResourceKind) [][]float64 {
	out := make([][]float64, len(services))
	forEach(len(services), func(i int) {
		d := &services[i]
		v := baseline.NewVPA()
		out[i] = make([]float64, days)
		for at := range days {
			cpu, mem := v.Target()
			out[i][at] = cpu
			if kind == model.ResourceMemory {
				out[i][at] = mem
			}
			for k, x := range d.values[at] {
				if kind == model.ResourceCPU {
					v.AddCPU(d.times[at][k], x)
				} else {
					v.AddMemory(d.times[at][k], x)
				}
			}
		}
	})
	return out
}

// WriteDriftCSV writes the drift study's results.
func WriteDriftCSV(w io.Writer, rows []DriftRow) error {
	cw := csv.NewWriter(w)
	if err := cw.Write([]string{"dataset", "resource", "policy", "margin", "service_days", "fail_lo", "fail_hi", "reserved", "change_rate", "median_abs_log2_ratio"}); err != nil {
		return err
	}
	f := func(v float64) string { return strconv.FormatFloat(v, 'g', 5, 64) }
	for _, r := range rows {
		if err := cw.Write([]string{r.Dataset, string(r.Resource), r.Policy, f(r.Margin), strconv.Itoa(r.ServiceDays),
			f(r.FailLow), f(r.FailHigh), f(r.Reserved), f(r.ChangeRate), f(r.MedianAbsLog2Ratio)}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
