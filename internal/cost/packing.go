package cost

import (
	"math"
	"sort"

	"github.com/anishc23/k8s-cost-optimizer/internal/model"
)

// Allocatable is the share of a node's capacity assumed to be available to pods
// after the kubelet, the operating system and per-node agents are accounted for.
const Allocatable = 0.90

// Pod is a resource reservation to be placed, in millicores and bytes.
type Pod struct{ CPU, Memory float64 }

// Pack counts the nodes needed to place pods on identical nodes, using best-fit
// decreasing on each pod's larger share of the node. Pods that do not fit on an
// empty node are returned separately.
//
// This is the step between a reduction in reserved capacity and a smaller bill:
// nodes are bought whole, and a node full in one resource strands the other. The
// heuristic ignores affinity, disruption budgets and mixed node types, so it
// describes a cluster free to repack, not one that will.
func Pack(pods []Pod, node Pod) (nodes, unplaceable int) {
	share := func(p Pod) float64 { return math.Max(p.CPU/node.CPU, p.Memory/node.Memory) }
	sorted := append([]Pod(nil), pods...)
	sort.Slice(sorted, func(i, j int) bool { return share(sorted[i]) > share(sorted[j]) })

	const slack = 1e-9
	var free []Pod // remaining shares per node
	for _, p := range sorted {
		c, m := p.CPU/node.CPU, p.Memory/node.Memory
		if c > 1+slack || m > 1+slack {
			unplaceable++
			continue
		}
		best, tightest := -1, math.Inf(1)
		for i, f := range free {
			if c <= f.CPU+slack && m <= f.Memory+slack {
				if left := (f.CPU - c) + (f.Memory - m); left < tightest {
					best, tightest = i, left
				}
			}
		}
		if best < 0 {
			free = append(free, Pod{1, 1})
			best = len(free) - 1
		}
		free[best].CPU -= c
		free[best].Memory -= m
	}
	return len(free), unplaceable
}

// ScaleDownThreshold is the utilisation, by requests, below which the Kubernetes
// cluster autoscaler considers removing a node by default.
const ScaleDownThreshold = 0.5

// ScaleDown estimates what the cluster autoscaler would do on its own, which is less
// than a full repack. Pods are first placed in the given order, each on the emptiest
// node that has room, as the default scheduler prefers, with a node added when none
// has. Then every request changes in place. Then nodes below the threshold are
// emptied, least used first, if all their pods fit elsewhere.
//
// It leaves out disruption budgets, affinity, system pods and pods that forbid
// eviction, each of which keeps nodes alive that this removes. If the changed requests
// no longer fit where the pods are, the overfull node is counted as it is.
func ScaleDown(current, recommended []Pod, node Pod) (before, after int) {
	type host struct {
		free Pod
		pods []Pod
	}
	const slack = 1e-9
	var hosts []*host
	fits := func(h *host, p Pod) bool { return p.CPU <= h.free.CPU+slack && p.Memory <= h.free.Memory+slack }
	for i := range current {
		p := Pod{current[i].CPU / node.CPU, current[i].Memory / node.Memory}
		if p.CPU > 1+slack || p.Memory > 1+slack {
			continue // left out of both counts, as in Pack
		}
		var best *host
		for _, h := range hosts {
			if fits(h, p) && (best == nil || h.free.CPU+h.free.Memory > best.free.CPU+best.free.Memory) {
				best = h
			}
		}
		if best == nil {
			best = &host{free: Pod{1, 1}}
			hosts = append(hosts, best)
		}
		best.free.CPU -= p.CPU
		best.free.Memory -= p.Memory
		best.pods = append(best.pods, Pod{recommended[i].CPU / node.CPU, recommended[i].Memory / node.Memory})
	}
	before = len(hosts)

	for _, h := range hosts {
		h.free = Pod{1, 1}
		for _, p := range h.pods {
			h.free.CPU -= p.CPU
			h.free.Memory -= p.Memory
		}
	}
	used := func(h *host) float64 { return 1 - math.Min(h.free.CPU, h.free.Memory) }
	sort.SliceStable(hosts, func(i, j int) bool { return used(hosts[i]) < used(hosts[j]) })
	removed := map[*host]bool{}
	for _, h := range hosts {
		// Nodes that received pods meanwhile are judged by what they hold now.
		if used(h) >= ScaleDownThreshold {
			continue
		}
		type move struct {
			to *host
			p  Pod
		}
		var moves []move
		ok := true
		for _, p := range h.pods {
			var to *host
			for _, o := range hosts {
				if o != h && !removed[o] && fits(o, p) && (to == nil || used(o) > used(to)) {
					to = o
				}
			}
			if to == nil {
				ok = false
				break
			}
			to.free.CPU -= p.CPU
			to.free.Memory -= p.Memory
			moves = append(moves, move{to, p})
		}
		for _, m := range moves {
			if ok {
				m.to.pods = append(m.to.pods, m.p)
			} else {
				m.to.free.CPU += m.p.CPU
				m.to.free.Memory += m.p.Memory
			}
		}
		if ok {
			removed[h] = true
		}
	}
	return before, before - len(removed)
}

// NodeEstimate translates recommendations into whole nodes.
type NodeEstimate struct {
	InstanceType     string `json:"instance_type"`
	NodesCurrent     int    `json:"nodes_current"`
	NodesRecommended int    `json:"nodes_recommended"`
	// NodesSpread and NodesAfterScaleDown describe a cluster that is not repacked but
	// left to the cluster autoscaler. See ScaleDown.
	NodesSpread         int `json:"nodes_spread"`
	NodesAfterScaleDown int `json:"nodes_after_scale_down"`
	// UnplaceablePods do not fit on one node of this type and are left out of
	// both counts.
	UnplaceablePods       int     `json:"unplaceable_pods"`
	CurrentMonthlyUSD     float64 `json:"current_monthly_usd"`
	RecommendedMonthlyUSD float64 `json:"recommended_monthly_usd"`
	MonthlySavingsUSD     float64 `json:"monthly_savings_usd"`
	SavingsFraction       float64 `json:"savings_fraction"`
}

// EstimateNodes packs the analysed workloads before and after the
// recommendations. Unlike Summary, it reports no saving until a whole node is no
// longer needed.
func EstimateNodes(recs []model.WorkloadRecommendation, it InstanceType) NodeEstimate {
	var current, recommended []Pod
	for _, r := range recs {
		var cur, rec Pod
		for _, c := range r.Containers {
			cur.CPU += c.CPU.Current
			cur.Memory += c.Memory.Current
			rec.CPU += deployed(c.CPU)
			rec.Memory += deployed(c.Memory)
		}
		for range r.Replicas {
			current = append(current, cur)
			recommended = append(recommended, rec)
		}
	}
	node := Pod{
		CPU:    it.VCPU * model.MilliPerCore * Allocatable,
		Memory: it.MemoryGiB * float64(model.BytesPerGi) * Allocatable,
	}
	out := NodeEstimate{InstanceType: it.Name}
	out.NodesCurrent, out.UnplaceablePods = Pack(current, node)
	out.NodesRecommended, _ = Pack(recommended, node)
	out.NodesSpread, out.NodesAfterScaleDown = ScaleDown(current, recommended, node)
	month := it.HourlyUSD * HoursPerMonth
	out.CurrentMonthlyUSD = float64(out.NodesCurrent) * month
	out.RecommendedMonthlyUSD = float64(out.NodesRecommended) * month
	out.MonthlySavingsUSD = out.CurrentMonthlyUSD - out.RecommendedMonthlyUSD
	if out.CurrentMonthlyUSD > 0 {
		out.SavingsFraction = out.MonthlySavingsUSD / out.CurrentMonthlyUSD
	}
	return out
}

// deployed is the request in force if the recommendation is followed.
func deployed(r model.ResourceRecommendation) float64 {
	if r.Decision == model.DecisionInsufficientData {
		return r.Current
	}
	return r.Target
}
