// Package baseline reimplements third-party recommendation algorithms so that
// they can be compared with this project's engine on identical inputs.
package baseline

import (
	"math"
	"time"
)

// VPA computes the target recommendation of the Kubernetes Vertical Pod
// Autoscaler with its default configuration.
//
// It covers the algorithm, not the system: exponentially bucketed histograms
// whose weights halve every 24 hours, CPU from the 90th percentile of samples,
// memory from the 90th percentile of daily peaks, and a 15% margin. Left out are
// the minimum resources (25m and 250Mi, meaningless for normalised traces) and
// the bump applied after an OOM kill, which the traces do not record.
//
// test/vpacompat checks this code against the upstream module, value for value.
// Goldilocks displays VPA recommendations, so these results describe it too.
type VPA struct {
	cpu, mem decaying
	memEnd   time.Time
	memPeak  float64
}

const (
	vpaPercentile = 0.9
	vpaMargin     = 0.15
	vpaHalfLife   = 24 * time.Hour
	vpaMemoryBin  = 24 * time.Hour
	vpaCPUWeight  = 0.1
	vpaGrowth     = 1.05
	vpaEpsilon    = 0.0001
)

// NewVPA returns an empty recommender for one container.
func NewVPA() *VPA {
	return &VPA{
		cpu: newDecaying(1000, 0.01), // cores
		mem: newDecaying(1e12, 1e7),  // bytes
	}
}

// AddCPU records a usage sample in millicores. Samples must be in time order.
func (v *VPA) AddCPU(t time.Time, milli float64) {
	v.cpu.add(t, milli/1000, vpaCPUWeight)
}

// AddMemory records a working-set sample in bytes. Only the peak of each 24-hour
// interval counts, so a new peak replaces the interval's previous one.
func (v *VPA) AddMemory(t time.Time, bytes float64) {
	if v.memEnd.IsZero() {
		v.memEnd = t
	}
	switch {
	case !t.Before(v.memEnd):
		v.memEnd = v.memEnd.Add(t.Sub(v.memEnd).Truncate(vpaMemoryBin) + vpaMemoryBin)
	case v.memPeak != 0 && bytes > v.memPeak:
		v.mem.add(v.memEnd, v.memPeak, -1)
	default:
		return
	}
	v.memPeak = bytes
	v.mem.add(v.memEnd, bytes, 1)
}

// Target returns the recommended requests in millicores and bytes.
func (v *VPA) Target() (milli, bytes float64) {
	return v.cpu.percentile(vpaPercentile) * 1000 * (1 + vpaMargin),
		v.mem.percentile(vpaPercentile) * (1 + vpaMargin)
}

// decaying is a histogram with exponentially growing buckets in which newer
// samples weigh more. Weights are relative to a fixed reference time; upstream
// moves the reference to avoid overflow, which 100 half-lives of history would
// need.
type decaying struct {
	first     float64
	weights   []float64
	total     float64
	reference time.Time
}

func newDecaying(maxValue, first float64) decaying {
	n := int(math.Ceil(logGrowth(maxValue*(vpaGrowth-1)/first+1))) + 1
	return decaying{first: first, weights: make([]float64, n)}
}

func logGrowth(x float64) float64 { return math.Log(x) / math.Log(vpaGrowth) }

func (d *decaying) add(t time.Time, value, weight float64) {
	if d.reference.IsZero() {
		d.reference = t.Round(vpaHalfLife)
	}
	b := 0
	if value >= d.first {
		b = min(int(logGrowth(value*(vpaGrowth-1)/d.first+1)), len(d.weights)-1)
	}
	w := weight * math.Exp2(float64(t.Sub(d.reference))/float64(vpaHalfLife))
	d.weights[b] += w
	d.total += w
	if weight < 0 && d.weights[b] < vpaEpsilon {
		d.weights[b] = 0
	}
}

// percentile returns the upper edge of the bucket holding the percentile.
func (d *decaying) percentile(p float64) float64 {
	last := -1
	for i, w := range d.weights {
		if w >= vpaEpsilon {
			last = i
		}
	}
	if last < 0 {
		return 0
	}
	sum, b := 0.0, 0
	for ; b < last; b++ {
		sum += d.weights[b]
		if sum >= p*d.total {
			break
		}
	}
	if b < len(d.weights)-1 {
		b++
	}
	if b == 0 {
		return 0
	}
	return d.first * (math.Pow(vpaGrowth, float64(b)) - 1) / (vpaGrowth - 1)
}
