package baseline

import (
	"math"
	"testing"
	"time"

	"github.com/anishc23/k8s-cost-optimizer/internal/calibrate"
	"github.com/anishc23/k8s-cost-optimizer/internal/stats"
)

var start = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// The full comparison with upstream is in test/vpacompat. These are the cases a
// change here is most likely to break.
func TestVPATarget(t *testing.T) {
	if c, m := NewVPA().Target(); c != 0 || m != 0 {
		t.Errorf("empty history gave %v, %v", c, m)
	}
	v := NewVPA()
	for i := range 288 {
		v.AddCPU(start.Add(time.Duration(i)*5*time.Minute), 500)
		v.AddMemory(start.Add(time.Duration(i)*5*time.Minute), 1e9)
	}
	c, m := v.Target()
	// The target is the upper edge of a 5% bucket plus 15%.
	if c < 500*1.15 || c > 500*1.15*1.06 || m < 1.15e9 || m > 1.15e9*1.06 {
		t.Errorf("constant usage gave %v, %v", c, m)
	}
}

// Cost of turning 7 days of one-minute samples into a recommendation.
func BenchmarkMethods(b *testing.B) {
	const n = 7 * 24 * 60
	usage := make([]float64, n)
	times := make([]time.Time, n)
	for i := range usage {
		usage[i] = 200 + 100*math.Sin(float64(i)/300) + float64(i%37)
		times[i] = start.Add(time.Duration(i) * time.Minute)
	}
	b.Run("summary (all statistics)", func(b *testing.B) {
		for b.Loop() {
			stats.Summarize(usage, 7*24*time.Hour, stats.LinearInterpolation)
		}
	})
	b.Run("maximum only", func(b *testing.B) {
		for b.Loop() {
			stats.Max(usage)
		}
	})
	b.Run("VPA", func(b *testing.B) {
		for b.Loop() {
			v := NewVPA()
			for i, x := range usage {
				v.AddCPU(times[i], x)
				v.AddMemory(times[i], x*1e6)
			}
			v.Target()
		}
	})
	b.Run("conformal score", func(b *testing.B) {
		for b.Loop() {
			calibrate.CPUNeed(usage[n*5/7:], 0.01)
			stats.Max(usage[:n*5/7])
		}
	})
}
