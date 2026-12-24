package cost

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/anishc23/k8s-cost-optimizer/internal/model"
)

func TestPackKnownCases(t *testing.T) {
	node := Pod{4, 16}
	for _, tc := range []struct {
		name               string
		pods               []Pod
		nodes, unplaceable int
	}{
		{"none", nil, 0, 0},
		{"exact fit", []Pod{{2, 8}, {2, 8}}, 1, 0},
		{"memory strands CPU", []Pod{{1, 16}, {1, 16}}, 2, 0},
		{"complementary shapes share", []Pod{{3, 2}, {1, 14}}, 1, 0},
		{"too large", []Pod{{5, 1}, {1, 1}}, 1, 1},
		{"thirds despite rounding", []Pod{{4.0 / 3, 1}, {4.0 / 3, 1}, {4.0 / 3, 1}}, 1, 0},
	} {
		if n, u := Pack(tc.pods, node); n != tc.nodes || u != tc.unplaceable {
			t.Errorf("%s: %d nodes, %d unplaceable; want %d, %d", tc.name, n, u, tc.nodes, tc.unplaceable)
		}
	}
}

// Any packing needs at least total/capacity nodes, and this one should stay
// close to that for small pods.
func TestPackStaysNearTheLowerBound(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	for range 50 {
		var pods []Pod
		var c, m float64
		for range 400 {
			p := Pod{rng.Float64() * 0.5, rng.Float64() * 2}
			pods = append(pods, p)
			c, m = c+p.CPU, m+p.Memory
		}
		lower := int(math.Ceil(math.Max(c/4, m/16)))
		if n, _ := Pack(pods, Pod{4, 16}); n < lower || n > lower+lower/10+1 {
			t.Errorf("%d nodes against a lower bound of %d", n, lower)
		}
	}
}

// The reason this estimate exists: a real reduction in requests that empties no
// node saves nothing.
func TestAllocationSavingsNeedNotFreeANode(t *testing.T) {
	it, err := InstanceByName("m5.xlarge")
	if err != nil {
		t.Fatal(err)
	}
	dec := func(cur, target float64) model.ResourceRecommendation {
		return model.ResourceRecommendation{Decision: model.DecisionDecrease, Current: cur, Target: target}
	}
	rec := model.WorkloadRecommendation{Replicas: 3, Containers: []model.ContainerRecommendation{{
		CPU: dec(1000, 500), Memory: dec(2<<30, 1<<30),
	}}}
	if e := EstimateNodes([]model.WorkloadRecommendation{rec}, it); e.NodesCurrent != 1 || e.MonthlySavingsUSD != 0 {
		t.Errorf("%+v", e)
	}
	rec.Replicas = 30
	if e := EstimateNodes([]model.WorkloadRecommendation{rec}, it); e.NodesCurrent != 10 || e.NodesRecommended != 5 {
		t.Errorf("%+v", e)
	}
}

func TestUndecidedContainersKeepTheirRequest(t *testing.T) {
	it, _ := InstanceByName("m5.xlarge")
	r := model.ResourceRecommendation{Decision: model.DecisionInsufficientData, Current: 3000}
	rec := model.WorkloadRecommendation{Replicas: 4, Containers: []model.ContainerRecommendation{{CPU: r}}}
	if e := EstimateNodes([]model.WorkloadRecommendation{rec}, it); e.NodesRecommended != 4 {
		t.Errorf("%+v", e)
	}
}

func BenchmarkPack(b *testing.B) {
	rng := rand.New(rand.NewPCG(1, 1))
	pods := make([]Pod, 20000)
	for i := range pods {
		pods[i] = Pod{rng.Float64(), rng.Float64() * 4}
	}
	for b.Loop() {
		Pack(pods, Pod{4, 16})
	}
}

func TestScaleDown(t *testing.T) {
	node := Pod{4, 16}
	many := func(n int, p Pod) []Pod {
		out := make([]Pod, n)
		for i := range out {
			out[i] = p
		}
		return out
	}
	for _, tc := range []struct {
		name          string
		from, to      []Pod
		before, after int
	}{
		{"no change", many(8, Pod{1, 4}), many(8, Pod{1, 4}), 2, 2},
		{"requests fall to a quarter", many(8, Pod{1, 4}), many(8, Pod{0.25, 1}), 2, 1},
		// Three nodes at 50% each: repacking would need two, the autoscaler does nothing.
		{"exactly at the threshold", many(12, Pod{1, 4}), many(12, Pod{0.5, 2}), 3, 3},
		{"requests grow", many(8, Pod{0.5, 2}), many(8, Pod{1, 4}), 1, 1},
		{"too large for any node", []Pod{{9, 1}}, []Pod{{1, 1}}, 0, 0},
	} {
		if b, a := ScaleDown(tc.from, tc.to, node); b != tc.before || a != tc.after {
			t.Errorf("%s: %d -> %d, want %d -> %d", tc.name, b, a, tc.before, tc.after)
		}
	}
}

// Whatever is removed, the remaining nodes must still hold every pod.
func TestScaleDownLeavesEnoughCapacity(t *testing.T) {
	rng := rand.New(rand.NewPCG(8, 9))
	for range 100 {
		var from, to []Pod
		for range 1 + rng.IntN(150) {
			p := Pod{rng.Float64() * 2, rng.Float64() * 8}
			f := 0.2 + 0.8*rng.Float64()
			from, to = append(from, p), append(to, Pod{p.CPU * f, p.Memory * f})
		}
		var c, m float64
		for _, p := range to {
			c, m = c+p.CPU/4, m+p.Memory/16
		}
		before, after := ScaleDown(from, to, Pod{4, 16})
		if after > before || float64(after) < math.Max(c, m)-1e-6 {
			t.Fatalf("%d -> %d nodes for %.1f nodes' worth of requests", before, after, math.Max(c, m))
		}
	}
}

func TestRegionalPrices(t *testing.T) {
	def, err := InstanceByName("m5.xlarge")
	if err != nil || def.Region != "us-east-1" || def.HourlyUSD != 0.192 {
		t.Fatalf("default %+v, %v", def, err)
	}
	fra, err := InstanceIn("m5.xlarge", "eu-central-1")
	if err != nil || fra.HourlyUSD <= def.HourlyUSD {
		t.Errorf("Frankfurt %+v, %v", fra, err)
	}
	if _, err := InstanceIn("m5.xlarge", "mars-1"); err == nil {
		t.Error("an unknown region must be refused, not priced as another")
	}
}
