package tracestudy

import (
	"github.com/anishc23/k8s-cost-optimizer/internal/cost"
	"github.com/anishc23/k8s-cost-optimizer/internal/model"
	"github.com/anishc23/k8s-cost-optimizer/internal/trace"
)

// PackingResult compares freed capacity with freed machines for one policy.
type PackingResult struct {
	Policy string `json:"policy"`
	// CPU and Memory are the total requests relative to the declared total.
	CPU    float64 `json:"cpu"`
	Memory float64 `json:"memory"`
	// Machines needed to hold every container, by best-fit decreasing.
	Machines int `json:"machines"`
	// ScaledDown is the number left if the declared placement is kept and a cluster
	// autoscaler removes what it can.
	ScaledDown  int `json:"scaled_down"`
	Unplaceable int `json:"unplaceable"`
}

// Packing places the study population on identical machines of the dataset's
// largest size under each policy.
func Packing(set *trace.Set, rows []Row) []PackingResult {
	node := cost.Pod{CPU: trace.MachineMilli(set.Manifest.Dataset), Memory: trace.MachineBytes(set.Manifest.Dataset)}
	type pair struct{ cpu, mem *Row }
	byID := map[string]*pair{}
	var ids []string
	for i := range rows {
		r := &rows[i]
		if r.Episode != "main" || !r.Primary() {
			continue
		}
		p := byID[r.ID]
		if p == nil {
			p = &pair{}
			byID[r.ID] = p
			ids = append(ids, r.ID)
		}
		if r.Resource == model.ResourceCPU {
			p.cpu = r
		} else {
			p.mem = r
		}
	}
	var out []PackingResult
	var declared []cost.Pod
	for _, policy := range []struct {
		name string
		of   func(*Row) float64
	}{
		{"declared", func(*Row) float64 { return 1 }},
		{"protocol default", func(r *Row) float64 { return r.Default }},
		{"revised default", func(r *Row) float64 { return r.Revised }},
		{"VPA", func(r *Row) float64 { return r.VPA }},
		{"perfect forecast", (*Row).Need},
	} {
		var pods []cost.Pod
		var cpu, mem, cpu0, mem0 float64
		for _, id := range ids {
			p := byID[id]
			pod := cost.Pod{
				CPU:    max(policy.of(p.cpu), Floor) * p.cpu.Request,
				Memory: max(policy.of(p.mem), Floor) * p.mem.Request,
			}
			pods = append(pods, pod)
			cpu, mem = cpu+pod.CPU, mem+pod.Memory
			cpu0, mem0 = cpu0+p.cpu.Request, mem0+p.mem.Request
		}
		r := PackingResult{Policy: policy.name, CPU: cpu / cpu0, Memory: mem / mem0}
		r.Machines, r.Unplaceable = cost.Pack(pods, node)
		if declared == nil {
			declared = pods
		}
		_, r.ScaledDown = cost.ScaleDown(declared, pods, node)
		out = append(out, r)
	}
	return out
}
