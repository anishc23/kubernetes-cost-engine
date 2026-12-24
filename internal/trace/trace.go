// Package trace turns public production cluster traces into usage histories the
// recommendation engine can be evaluated on.
//
// It is the external counterpart of internal/simulator, and the difference
// between the two must never be blurred: the simulator knows the demand it
// generated, while a trace records only usage. Nothing in this package is called
// ground truth. What can and cannot be concluded from observed usage is handled
// in internal/tracestudy and set out in research/datasets.md.
package trace

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Step is the resolution all traces are normalised to. It is the native reporting
// period of the Google trace; the finer Alibaba samples are aggregated to it so
// that the two datasets are analysed at the same resolution.
const Step = 5 * time.Minute

// Container is the usage history of one container (Alibaba) or task (Google).
//
// Series are indexed by Step from the start of the trace. A missing observation
// is NaN; it is never filled in.
type Container struct {
	ID string `json:"id"`
	// Group identifies containers that run the same service (an Alibaba app, a
	// Google job) and would share one request in Kubernetes. Rank orders the
	// selected containers within a group; rank 0 is used wherever independent
	// observations are needed.
	Group string `json:"group"`
	Rank  int    `json:"rank"`
	// Stratum is a dataset-specific label kept for breakdowns.
	Stratum string `json:"stratum,omitempty"`

	CPURequest float64 `json:"cpu_request"` // millicores, nominal
	MemRequest float64 `json:"mem_request"` // bytes, nominal

	CPU     []float32 `json:"-"` // mean over the step
	CPUPeak []float32 `json:"-"` // largest value reported within the step
	Mem     []float32 `json:"-"`
	MemPeak []float32 `json:"-"`
}

func newContainer(id, group string, n int) *Container {
	c := &Container{ID: id, Group: group}
	for _, s := range []*[]float32{&c.CPU, &c.CPUPeak, &c.Mem, &c.MemPeak} {
		*s = make([]float32, n)
		for i := range *s {
			(*s)[i] = float32(math.NaN())
		}
	}
	return c
}

// Coverage is the fraction of steps that have an observation.
func (c *Container) Coverage() float64 {
	n := 0
	for _, v := range c.CPU {
		if v == v {
			n++
		}
	}
	return float64(n) / float64(len(c.CPU))
}

// Set is a normalised trace.
type Set struct {
	Manifest   Manifest
	Containers []*Container
}

// Manifest records where a Set came from and what was discarded on the way.
type Manifest struct {
	Dataset     string    `json:"dataset"`
	Source      string    `json:"source"`
	Licence     string    `json:"licence"`
	GeneratedAt time.Time `json:"generated_at"`
	StepSeconds int       `json:"step_seconds"`
	Steps       int       `json:"steps"`
	// UsageCapped is true when the platform prevented usage from exceeding the
	// request, so that a series touching it is right-censored.
	UsageCapped bool `json:"usage_capped"`
	// Inputs maps each raw input to its SHA-256.
	Inputs      map[string]string `json:"inputs"`
	RowsRead    int64             `json:"rows_read"`
	RowsKept    int64             `json:"rows_kept"`
	RowsInvalid int64             `json:"rows_invalid"`
	MinCoverage float64           `json:"min_coverage"`
	MaxPerGroup int               `json:"max_per_group"`
	// Excluded counts candidates dropped, by reason. Selection effects are part
	// of the result, so they are recorded rather than only described.
	Excluded map[string]int `json:"excluded"`
	Selected int            `json:"selected"`
	Groups   int            `json:"groups"`
}

// finish applies the coverage filter, re-ranks groups and completes the manifest.
func (s *Set) finish() {
	kept := s.Containers[:0]
	for _, c := range s.Containers {
		if c.Coverage() < s.Manifest.MinCoverage {
			s.Manifest.Excluded["coverage"]++
			continue
		}
		kept = append(kept, c)
	}
	s.Containers = kept
	sort.Slice(kept, func(i, j int) bool {
		if kept[i].Group != kept[j].Group {
			return kept[i].Group < kept[j].Group
		}
		return order(kept[i].ID) < order(kept[j].ID)
	})
	groups := 0
	for i, c := range kept {
		c.Rank = 0
		if i > 0 && kept[i-1].Group == c.Group {
			c.Rank = kept[i-1].Rank + 1
		} else {
			groups++
		}
	}
	s.Manifest.Selected = len(kept)
	s.Manifest.Groups = groups
	s.Manifest.GeneratedAt = time.Now().UTC().Truncate(time.Second)
	s.Manifest.StepSeconds = int(Step / time.Second)
}

// order gives identifiers a fixed pseudo-random order, so that a subset chosen
// by it depends on neither usage nor file position.
func order(id string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(id))
	x := h.Sum64()
	// FNV alone leaves nearby identifiers correlated in the high bits.
	x ^= x >> 33
	x *= 0xff51afd7ed558ccd
	return x ^ x>>33
}

// Half assigns an identifier to one of two halves, for calibration and test.
func Half(id string) int { return int(order("half/"+id) >> 63) }

// Save writes the set as <base>.json (manifest and container metadata) and
// <base>.f32 (the series, little-endian float32, four per container).
func (s *Set) Save(base string) error {
	if err := os.MkdirAll(filepath.Dir(base), 0o755); err != nil {
		return err
	}
	meta, err := json.MarshalIndent(struct {
		Manifest   Manifest     `json:"manifest"`
		Containers []*Container `json:"containers"`
	}{s.Manifest, s.Containers}, "", " ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(base+".json", meta, 0o644); err != nil {
		return err
	}
	f, err := os.Create(base + ".f32")
	if err != nil {
		return err
	}
	w := bufio.NewWriterSize(f, 1<<20)
	for _, c := range s.Containers {
		for _, series := range [][]float32{c.CPU, c.CPUPeak, c.Mem, c.MemPeak} {
			if err := binary.Write(w, binary.LittleEndian, series); err != nil {
				f.Close()
				return err
			}
		}
	}
	if err := w.Flush(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Load reads a set written by Save.
func Load(base string) (*Set, error) {
	b, err := os.ReadFile(base + ".json")
	if err != nil {
		return nil, err
	}
	var meta struct {
		Manifest   Manifest     `json:"manifest"`
		Containers []*Container `json:"containers"`
	}
	if err := json.Unmarshal(b, &meta); err != nil {
		return nil, fmt.Errorf("parse %s.json: %w", base, err)
	}
	f, err := os.Open(base + ".f32")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	for _, c := range meta.Containers {
		for _, series := range []*[]float32{&c.CPU, &c.CPUPeak, &c.Mem, &c.MemPeak} {
			*series = make([]float32, meta.Manifest.Steps)
			if err := binary.Read(r, binary.LittleEndian, *series); err != nil {
				return nil, fmt.Errorf("read %s.f32: %w", base, err)
			}
		}
	}
	if _, err := r.ReadByte(); err != io.EOF {
		return nil, fmt.Errorf("%s.f32 is longer than its manifest describes", base)
	}
	return &Set{Manifest: meta.Manifest, Containers: meta.Containers}, nil
}

// MachineMilli and MachineBytes are the capacity of the dataset's largest machine
// in the nominal units used for requests.
func MachineMilli(dataset string) float64 {
	if dataset == "alibaba-2018" {
		return alibabaMachineMilli
	}
	return googleMachineMilli
}

func MachineBytes(dataset string) float64 {
	if dataset == "alibaba-2018" {
		return alibabaMachineBytes
	}
	return googleMachineBytes
}
