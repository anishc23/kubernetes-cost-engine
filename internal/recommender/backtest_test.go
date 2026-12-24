package recommender

import (
	"math"
	"testing"
	"time"

	"github.com/anishc23/k8s-cost-optimizer/internal/model"
)

func stepSeries(n int, value func(i int) float64) model.Series {
	s := model.Series{Step: time.Minute}
	for i := range n {
		s.Samples = append(s.Samples, model.Sample{Timestamp: time.Unix(1_700_000_000, 0).Add(time.Duration(i) * time.Minute), Value: value(i)})
	}
	return s
}

func TestRequiredMargin(t *testing.T) {
	e, err := NewEngine(DefaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	const day = 24 * 60
	// Usage grows by half in the final day.
	grows := stepSeries(4*day, func(i int) float64 {
		if i >= 3*day {
			return 150
		}
		return 100
	})
	if m, ok := e.RequiredMargin(model.ResourceMemory, grows, 24*time.Hour); !ok || math.Abs(m-1.5) > 1e-9 {
		t.Errorf("memory margin = %v, %v", m, ok)
	}
	if m, ok := e.RequiredMargin(model.ResourceCPU, grows, 24*time.Hour); !ok || math.Abs(m-1.485) > 1e-3 {
		t.Errorf("cpu margin = %v, %v, want 1.5 less 1%%", m, ok)
	}
	for name, s := range map[string]model.Series{
		"empty":        {},
		"past shorter": stepSeries(day+day/2, func(int) float64 { return 1 }),
		"idle":         stepSeries(4*day, func(int) float64 { return 0 }),
	} {
		if _, ok := e.RequiredMargin(model.ResourceMemory, s, 24*time.Hour); ok {
			t.Errorf("%s: should not produce a margin", name)
		}
	}
}
