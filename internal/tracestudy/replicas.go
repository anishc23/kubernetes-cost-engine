package tracestudy

import (
	"encoding/csv"
	"io"
	"math"
	"strconv"

	"github.com/anishc23/k8s-cost-optimizer/internal/calibrate"
	"github.com/anishc23/k8s-cost-optimizer/internal/model"
	"github.com/anishc23/k8s-cost-optimizer/internal/stats"
	"github.com/anishc23/k8s-cost-optimizer/internal/trace"
)

// ReplicaRow compares ways of reducing several replicas' usage to the one series
// that their shared request is sized from.
type ReplicaRow struct {
	Dataset, Group string
	Replicas       int
	Resource       model.ResourceKind
	Request        float64
	// Statistic of each aggregate, as a fraction of the request: p99 for CPU and
	// the maximum for memory, matching the shipped policy.
	Sum, Average, Envelope, Pooled float64
	// Need is the request that every replica would have fitted on the held-out
	// period, that is the largest need among them.
	Need float64
}

// Replicas runs the comparison on every group with at least three containers of
// the same declared size, using the main episode.
func Replicas(set *trace.Set) []ReplicaRow {
	e := Episodes(set.Manifest.Steps)[0]
	groups := map[string][]*trace.Container{}
	var names []string
	for _, c := range set.Containers {
		if _, ok := groups[c.Group]; !ok {
			names = append(names, c.Group)
		}
		groups[c.Group] = append(groups[c.Group], c)
	}
	var rows []ReplicaRow
	for _, g := range names {
		cs := groups[g]
		if len(cs) < 3 || !sameSize(cs) {
			continue
		}
		rows = append(rows,
			replicaRow(set, cs, e, model.ResourceCPU, cs[0].CPURequest, func(c *trace.Container) []float32 { return c.CPU }),
			replicaRow(set, cs, e, model.ResourceMemory, cs[0].MemRequest, func(c *trace.Container) []float32 { return c.MemPeak }))
	}
	return rows
}

func sameSize(cs []*trace.Container) bool {
	for _, c := range cs[1:] {
		if c.CPURequest != cs[0].CPURequest || c.MemRequest != cs[0].MemRequest {
			return false
		}
	}
	return true
}

func replicaRow(set *trace.Set, cs []*trace.Container, e Episode, kind model.ResourceKind, request float64, get func(*trace.Container) []float32) ReplicaRow {
	var sums, avgs, envelope, pooled []float64
	for i := e.FitFrom; i < e.FitTo; i++ {
		sum, top, n := 0.0, 0.0, 0
		for _, c := range cs {
			if v := float64(get(c)[i]); !math.IsNaN(v) {
				sum += v
				top = math.Max(top, v)
				n++
				pooled = append(pooled, v)
			}
		}
		if n > 0 {
			sums, avgs, envelope = append(sums, sum), append(avgs, sum/float64(n)), append(envelope, top)
		}
	}
	need := 0.0
	for _, c := range cs {
		eval := series(kind, get(c), e.FitTo, e.EvalTo).Values()
		if kind == model.ResourceCPU {
			need = math.Max(need, calibrate.CPUNeed(eval, MaxUnserved))
		} else {
			need = math.Max(need, calibrate.MemoryNeed(eval))
		}
	}
	p := 0.99
	if kind == model.ResourceMemory {
		p = 1
	}
	q := func(v []float64) float64 { return stats.Percentile(v, p, stats.LinearInterpolation) / request }
	return ReplicaRow{
		Dataset: set.Manifest.Dataset, Group: cs[0].Group, Replicas: len(cs), Resource: kind, Request: request,
		Sum: q(sums), Average: q(avgs), Envelope: q(envelope), Pooled: q(pooled), Need: need / request,
	}
}

// WriteReplicaCSV writes the replica comparison.
func WriteReplicaCSV(w io.Writer, rows []ReplicaRow) error {
	cw := csv.NewWriter(w)
	if err := cw.Write([]string{"dataset", "group", "replicas", "resource", "request", "sum", "average", "envelope", "pooled", "need"}); err != nil {
		return err
	}
	f := func(v float64) string { return strconv.FormatFloat(v, 'g', 4, 64) }
	for _, r := range rows {
		if err := cw.Write([]string{r.Dataset, r.Group, strconv.Itoa(r.Replicas), string(r.Resource), f(r.Request),
			f(r.Sum), f(r.Average), f(r.Envelope), f(r.Pooled), f(r.Need)}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
