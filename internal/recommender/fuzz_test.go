package recommender

import (
	"encoding/binary"
	"math"
	"testing"
	"time"

	"github.com/anishc23/k8s-cost-optimizer/internal/model"
)

// FuzzRecommend drives the engine with arbitrary series, requests and evidence,
// and checks the properties an operator relies on whatever the input.
func FuzzRecommend(f *testing.F) {
	f.Add([]byte("0123456789abcdef0123456789abcdef"), 1000.0, 0, true, uint8(120))
	f.Add([]byte{}, 0.0, 3, false, uint8(0))
	f.Fuzz(func(t *testing.T, raw []byte, current float64, ooms int, evidence bool, repeat uint8) {
		if math.IsNaN(current) || current < 0 || current > 1e15 || ooms < 0 {
			t.Skip("not a request Kubernetes can hold")
		}
		var values []float64
		for i := 0; i+4 <= len(raw); i += 4 {
			values = append(values, float64(binary.LittleEndian.Uint32(raw[i:])))
		}
		start := time.Unix(1_700_000_000, 0)
		s := model.Series{Step: time.Minute}
		for r := 0; r <= int(repeat); r++ {
			for _, v := range values {
				s.Samples = append(s.Samples, model.Sample{Timestamp: start.Add(time.Duration(len(s.Samples)) * time.Minute), Value: v})
			}
		}
		w := model.Workload{Containers: []model.Container{{
			Name:     "c",
			Declared: model.ResourceRequests{CPURequest: model.Millicores(current), MemoryRequest: model.Bytes(current)},
			CPU:      s, Memory: s,
		}}}
		if evidence {
			now := time.Now()
			w.Evidence = map[string]model.RestartEvidence{"c": {OOMKills: ooms, LastOOM: &now}}
		}
		e, err := NewEngine(DefaultPolicy())
		if err != nil {
			t.Fatal(err)
		}
		c := e.Recommend(w).Containers[0]
		for _, r := range []model.ResourceRecommendation{c.CPU, c.Memory} {
			if math.IsNaN(r.Target) || math.IsInf(r.Target, 0) || r.Target < 0 {
				t.Fatalf("%s target is %v", r.Resource, r.Target)
			}
			if r.Reason == "" {
				t.Fatalf("%s decision %s has no reason", r.Resource, r.Decision)
			}
			switch r.Decision {
			case model.DecisionDecrease:
				if r.Target >= r.Current {
					t.Fatalf("decrease from %v to %v", r.Current, r.Target)
				}
			case model.DecisionIncrease:
				if r.Target <= r.Current {
					t.Fatalf("increase from %v to %v", r.Current, r.Target)
				}
			}
		}
		if c.Memory.Decision == model.DecisionDecrease && (!evidence || ooms > 0) {
			t.Fatalf("memory reduced with evidence=%v and %d OOM kills", evidence, ooms)
		}
		if c.Memory.Decision == model.DecisionDecrease && c.Memory.Target < s.Values()[0] {
			t.Fatalf("memory target %v is below an observed value", c.Memory.Target)
		}
	})
}
