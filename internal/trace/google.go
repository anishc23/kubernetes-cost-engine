package trace

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
)

// The Google trace normalises CPU and memory to the largest machine in the cell.
// These nominal capacities turn the fractions back into engine units. Every
// reported result is a ratio to the request, so their size does not matter beyond
// keeping values clear of the engine's rounding.
const (
	googleMachineMilli = 32_000
	googleMachineBytes = 128 << 30
	googleStartMicros  = 600_000_000 // the trace begins at t=600 s
)

// GoogleOptions configures ingestion of clusterdata-2011-2.
type GoogleOptions struct {
	Dir         string // holds task_events/ and task_usage/
	Days        int
	MaxPerGroup int
	MinCoverage float64
}

type taskKey struct {
	job   uint64
	index uint32
}

// IngestGoogle selects tasks that were running when the trace began and builds
// their usage history.
//
// Requests come from task events. Tasks whose request changed during the period
// are excluded: a before-and-after comparison against one request is meaningless
// for them.
func IngestGoogle(o GoogleOptions) (*Set, error) {
	steps := o.Days * 288
	s := &Set{Manifest: Manifest{
		Dataset: "google-2011", Source: "Google ClusterData 2011-2 (gs://clusterdata-2011-2)", Licence: "CC-BY 4.0",
		Steps: steps, MinCoverage: o.MinCoverage, MaxPerGroup: o.MaxPerGroup,
		Inputs: map[string]string{}, Excluded: map[string]int{},
	}}
	events, err := filepath.Glob(filepath.Join(o.Dir, "task_events", "*.csv.gz"))
	if err != nil {
		return nil, err
	}
	usage, err := filepath.Glob(filepath.Join(o.Dir, "task_usage", "*.csv.gz"))
	if err != nil {
		return nil, err
	}
	if len(events) == 0 || len(usage) == 0 {
		return nil, fmt.Errorf("no trace files under %s", o.Dir)
	}
	end := uint64(googleStartMicros) + uint64(steps)*uint64(Step.Microseconds())

	// Pass 1: requests at the start, and any later change.
	type request struct{ cpu, mem float64 }
	initial := map[taskKey]request{}
	priority := map[uint64]int{}
	changed := map[taskKey]bool{}
	var mu sync.Mutex
	// The first file defines the population and must be read before the rest.
	sort.Strings(events)
	scan := func(path string, first bool) error {
		return s.eachRow(path, func(f [][]byte) error {
			if len(f) < 11 {
				return errRow
			}
			t, err1 := strconv.ParseUint(string(f[0]), 10, 64)
			k, err2 := parseTask(f[2], f[3])
			if err1 != nil || err2 != nil {
				return errRow
			}
			if t > end && t != math.MaxInt64 {
				return nil
			}
			cpu, mem := parseFloat(f[9]), parseFloat(f[10])
			if math.IsNaN(cpu) || math.IsNaN(mem) {
				return nil
			}
			r := request{cpu, mem}
			mu.Lock()
			defer mu.Unlock()
			if first && t == 0 {
				initial[k] = r
				p, _ := strconv.Atoi(string(f[8]))
				priority[k.job] = p
				return nil
			}
			if old, ok := initial[k]; ok && old != r {
				changed[k] = true
			}
			return nil
		})
	}
	if err := scan(events[0], true); err != nil {
		return nil, err
	}
	if err := parallel(events[1:], func(p string) error { return scan(p, false) }); err != nil {
		return nil, err
	}

	// Choose the tasks to follow before looking at any usage.
	byJob := map[uint64][]taskKey{}
	for k, r := range initial {
		switch {
		case r.cpu <= 0 || r.mem <= 0:
			s.Manifest.Excluded["no request"]++
		case changed[k]:
			s.Manifest.Excluded["request changed"]++
		default:
			byJob[k.job] = append(byJob[k.job], k)
		}
	}
	selected := map[taskKey]*accumulator{}
	for job, ks := range byJob {
		sort.Slice(ks, func(i, j int) bool { return order(ks[i].String()) < order(ks[j].String()) })
		if len(ks) > o.MaxPerGroup {
			s.Manifest.Excluded["group limit"] += len(ks) - o.MaxPerGroup
			ks = ks[:o.MaxPerGroup]
		}
		for _, k := range ks {
			c := newContainer(k.String(), strconv.FormatUint(job, 10), steps)
			c.CPURequest = initial[k].cpu * googleMachineMilli
			c.MemRequest = initial[k].mem * googleMachineBytes
			c.Stratum = googleTier(priority[job])
			selected[k] = &accumulator{c: c, weight: make([]float32, steps)}
		}
	}

	// Pass 2: usage. Records may straddle or split a reporting period, so means
	// are weighted by the time each record covers.
	if err := parallel(usage, func(path string) error {
		return s.eachRow(path, func(f [][]byte) error {
			if len(f) < 14 {
				return errRow
			}
			k, err := parseTask(f[2], f[3])
			if err != nil {
				return errRow
			}
			a, ok := selected[k]
			if !ok {
				return nil
			}
			from, err1 := strconv.ParseUint(string(f[0]), 10, 64)
			to, err2 := strconv.ParseUint(string(f[1]), 10, 64)
			if err1 != nil || err2 != nil || to <= from || from < googleStartMicros {
				return errRow
			}
			i := int((from - googleStartMicros) / uint64(Step.Microseconds()))
			if i >= steps {
				return nil
			}
			cpu, mem := parseFloat(f[5]), parseFloat(f[6])
			memPeak, cpuPeak := parseFloat(f[10]), parseFloat(f[13])
			if math.IsNaN(cpu) || math.IsNaN(mem) {
				return errRow
			}
			// A zero maximum beside non-zero usage means it was not recorded.
			memPeak, cpuPeak = math.Max(memPeak, mem), math.Max(cpuPeak, cpu)
			a.add(i, float32(to-from)/1e6,
				cpu*googleMachineMilli, cpuPeak*googleMachineMilli, mem*googleMachineBytes, memPeak*googleMachineBytes)
			atomic.AddInt64(&s.Manifest.RowsKept, 1)
			return nil
		})
	}); err != nil {
		return nil, err
	}
	for _, a := range selected {
		s.Containers = append(s.Containers, a.finish())
	}
	s.finish()
	return s, nil
}

// googleTier follows the priority bands in the trace's documentation.
func googleTier(p int) string {
	switch {
	case p >= 9:
		return "production"
	case p <= 1:
		return "free"
	default:
		return "middle"
	}
}

func (k taskKey) String() string { return fmt.Sprintf("%d/%d", k.job, k.index) }

func parseTask(job, index []byte) (taskKey, error) {
	j, err := strconv.ParseUint(string(job), 10, 64)
	if err != nil {
		return taskKey{}, err
	}
	i, err := strconv.ParseUint(string(index), 10, 32)
	return taskKey{j, uint32(i)}, err
}

// accumulator averages samples into steps.
type accumulator struct {
	mu     sync.Mutex
	c      *Container
	weight []float32
}

func (a *accumulator) add(i int, w float32, cpu, cpuPeak, mem, memPeak float64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.weight[i] == 0 {
		a.c.CPU[i], a.c.Mem[i], a.c.CPUPeak[i], a.c.MemPeak[i] = 0, 0, 0, 0
	}
	a.weight[i] += w
	a.c.CPU[i] += w * float32(cpu)
	a.c.Mem[i] += w * float32(mem)
	a.c.CPUPeak[i] = max(a.c.CPUPeak[i], float32(cpuPeak))
	a.c.MemPeak[i] = max(a.c.MemPeak[i], float32(memPeak))
}

func (a *accumulator) finish() *Container {
	for i, w := range a.weight {
		if w > 0 {
			a.c.CPU[i] /= w
			a.c.Mem[i] /= w
		}
	}
	return a.c
}

// errRow marks a malformed row, which is counted and skipped.
var errRow = errors.New("malformed row")

// eachRow streams a gzipped CSV file. The files contain no quoted fields.
func (s *Set) eachRow(path string, fn func(fields [][]byte) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	gz, err := gzip.NewReader(io.TeeReader(f, h))
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	sc := bufio.NewScanner(gz)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	fields := make([][]byte, 0, 24)
	var read, bad int64
	for sc.Scan() {
		read++
		fields = splitFields(sc.Bytes(), fields[:0])
		if err := fn(fields); err == errRow {
			bad++
		} else if err != nil {
			return err
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	atomic.AddInt64(&s.Manifest.RowsRead, read)
	atomic.AddInt64(&s.Manifest.RowsInvalid, bad)
	rel := filepath.Join(filepath.Base(filepath.Dir(path)), filepath.Base(path))
	inputsMu.Lock()
	s.Manifest.Inputs[rel] = hex.EncodeToString(h.Sum(nil))
	inputsMu.Unlock()
	return nil
}

var inputsMu sync.Mutex

func splitFields(line []byte, out [][]byte) [][]byte {
	for {
		i := bytes.IndexByte(line, ',')
		if i < 0 {
			return append(out, line)
		}
		out = append(out, line[:i])
		line = line[i+1:]
	}
}

func parseFloat(b []byte) float64 {
	v, err := strconv.ParseFloat(string(b), 64)
	if err != nil {
		return math.NaN()
	}
	return v
}

// parallel runs fn over items, two workers short of the machine so that it stays
// usable, and returns the first error.
func parallel(items []string, fn func(string) error) error {
	ch := make(chan string)
	errs := make(chan error, len(items))
	var wg sync.WaitGroup
	for range max(1, runtime.NumCPU()-2) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for it := range ch {
				if err := fn(it); err != nil {
					errs <- err
				}
			}
		}()
	}
	for _, it := range items {
		ch <- it
	}
	close(ch)
	wg.Wait()
	close(errs)
	return <-errs
}
