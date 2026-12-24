package trace

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func gz(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, _ = w.Write([]byte(content))
	_ = w.Close()
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func tarGz(t *testing.T, content string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	if err := w.WriteHeader(&tar.Header{Name: "x.csv", Mode: 0o644, Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(content))
	_ = w.Close()
	_ = z.Close()
	return b.Bytes()
}

func byID(s *Set) map[string]*Container {
	m := map[string]*Container{}
	for _, c := range s.Containers {
		m[c.ID] = c
	}
	return m
}

// usageRow writes a task_usage row; only the columns the reader uses are filled.
func usageRow(from, to uint64, job, idx int, cpu, mem, memMax, cpuMax float64) string {
	return fmt.Sprintf("%d,%d,%d,%d,9,%g,%g,,,,%g,,,%g,,,,,,\n", from, to, job, idx, cpu, mem, memMax, cpuMax)
}

func TestIngestGoogle(t *testing.T) {
	dir := t.TempDir()
	event := func(at uint64, job, idx, typ int, cpu, mem string) string {
		return fmt.Sprintf("%d,,%d,%d,9,%d,u,0,9,%s,%s,,\n", at, job, idx, typ, cpu, mem)
	}
	gz(t, filepath.Join(dir, "task_events", "part-00000-of-00500.csv.gz"),
		event(0, 1, 0, 1, "0.5", "0.25")+
			event(0, 2, 0, 1, "0.5", "0.25")+ // changes its request below
			event(0, 3, 0, 1, "0", "0.25")+ // no request
			event(0, 4, 0, 1, "0.5", "0.25")+ // mostly unobserved
			event(700e6, 5, 0, 1, "0.5", "0.25")) // starts after the trace does
	gz(t, filepath.Join(dir, "task_events", "part-00001-of-00500.csv.gz"), event(900e6, 2, 0, 8, "0.6", "0.25"))

	const step = 300_000_000
	var usage strings.Builder
	for i := uint64(0); i < 288; i++ {
		at := googleStartMicros + i*step
		for _, job := range []int{1, 2, 3, 5} {
			if job == 1 && i == 1 {
				// One period reported in two parts of 100 s and 200 s.
				usage.WriteString(usageRow(at, at+100e6, 1, 0, 0.3, 0.1, 0.12, 0.6))
				usage.WriteString(usageRow(at+100e6, at+step, 1, 0, 0.0, 0.1, 0.2, 0.1))
				continue
			}
			usage.WriteString(usageRow(at, at+step, job, 0, 0.1, 0.05, 0, 0))
		}
	}
	usage.WriteString(usageRow(googleStartMicros, googleStartMicros+step, 4, 0, 0.1, 0.05, 0, 0))
	usage.WriteString("garbage\n")
	usage.WriteString(usageRow(googleStartMicros+288*step, googleStartMicros+289*step, 1, 0, 9, 9, 9, 9)) // past the end
	gz(t, filepath.Join(dir, "task_usage", "part-00000-of-00500.csv.gz"), usage.String())

	s, err := IngestGoogle(GoogleOptions{Dir: dir, Days: 1, MaxPerGroup: 4, MinCoverage: 0.95})
	if err != nil {
		t.Fatal(err)
	}
	got := byID(s)
	if len(got) != 1 || got["1/0"] == nil {
		t.Fatalf("selected %v, want only 1/0", got)
	}
	c := got["1/0"]
	if c.CPURequest != 16000 || c.MemRequest != 32<<30 || c.Stratum != "production" {
		t.Errorf("request %v / %v, stratum %s", c.CPURequest, c.MemRequest, c.Stratum)
	}
	if want := float32(0.1 * googleMachineMilli); c.CPU[1] != want {
		t.Errorf("split period: mean %v, want the time-weighted %v", c.CPU[1], want)
	}
	if c.CPUPeak[1] != 0.6*googleMachineMilli || math.Abs(float64(c.MemPeak[1])/googleMachineBytes-0.2) > 1e-6 {
		t.Errorf("split period: peaks %v, %v", c.CPUPeak[1], c.MemPeak[1])
	}
	// A missing maximum is replaced by the mean rather than read as zero.
	if c.MemPeak[0] != c.Mem[0] || c.CPUPeak[0] != c.CPU[0] {
		t.Error("peak below mean")
	}
	ex := s.Manifest.Excluded
	if ex["request changed"] != 1 || ex["no request"] != 1 || ex["coverage"] != 1 || s.Manifest.RowsInvalid != 1 {
		t.Errorf("excluded %v, invalid %d", ex, s.Manifest.RowsInvalid)
	}
	if len(s.Manifest.Inputs) != 3 {
		t.Errorf("inputs %v", s.Manifest.Inputs)
	}
}

func alibabaDir(t *testing.T, usage string, truncate int) string {
	t.Helper()
	dir := t.TempDir()
	meta := "c_1,m_1,0,app_1,started,400,400,1.5\nc_1,m_1,50,app_1,started,400,400,1.5\n" +
		"c_2,m_1,0,app_1,started,400,800,1.5\nc_3,m_1,0,app_2,started,400,400,0\n"
	if err := os.WriteFile(filepath.Join(dir, "container_meta.tar.gz"), tarGz(t, meta), 0o644); err != nil {
		t.Fatal(err)
	}
	b := tarGz(t, usage)
	b = b[:len(b)-truncate]
	if err := os.MkdirAll(filepath.Join(dir, "chunks"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Split mid-stream, as range requests do.
	for i, part := range [][]byte{b[:len(b)/3], b[len(b)/3:]} {
		if err := os.WriteFile(filepath.Join(dir, "chunks", fmt.Sprintf("%04d", i)), part, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestIngestAlibaba(t *testing.T) {
	var u strings.Builder
	for i := range 288 {
		at := alibabaStartSeconds + i*300
		fmt.Fprintf(&u, "c_1,m_1,%d,10,50,,,,0,0,1\n", at)
		fmt.Fprintf(&u, "c_1,m_1,%d,30,60,,,,0,0,1\n", at+200)
		fmt.Fprintf(&u, "c_1,m_1,%d,101,-1,,,,0,0,1\n", at+210) // documented invalid values
		fmt.Fprintf(&u, "c_2,m_1,%d,10,50,,,,0,0,1\n", at)
	}
	s, err := IngestAlibaba(AlibabaOptions{Dir: alibabaDir(t, u.String(), 0), Days: 1, MaxPerGroup: 4, MinCoverage: 0.95})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Containers) != 1 {
		t.Fatalf("selected %d containers, want 1", len(s.Containers))
	}
	c := s.Containers[0]
	if c.CPURequest != 4000 || c.CPU[5] != 800 || c.CPUPeak[5] != 1200 {
		t.Errorf("request %v mean %v peak %v", c.CPURequest, c.CPU[5], c.CPUPeak[5])
	}
	if r := float64(c.MemPeak[5]) / c.MemRequest; math.Abs(r-0.6) > 1e-6 {
		t.Errorf("memory peak ratio %v", r)
	}
	ex := s.Manifest.Excluded
	if ex["request differs from limit"] != 1 || ex["no request"] != 1 || s.Manifest.RowsInvalid != 288 {
		t.Errorf("excluded %v, invalid %d", ex, s.Manifest.RowsInvalid)
	}
}

// A prefix of the published file ends mid-stream. Whatever decompresses is used
// and the partial last line is discarded.
func TestAlibabaPrefixIsAccepted(t *testing.T) {
	var u strings.Builder
	for i := range 20000 {
		fmt.Fprintf(&u, "c_1,m_1,%d,%d,50,,,,0,0,1\n", alibabaStartSeconds+(i*37)%86400, (i*7919)%100)
	}
	s, err := IngestAlibaba(AlibabaOptions{Dir: alibabaDir(t, u.String(), 5000), Days: 1, MaxPerGroup: 4, MinCoverage: 0.95})
	if err != nil {
		t.Fatal(err)
	}
	if n := s.Manifest.RowsKept; n < 1000 || n >= 20000 || s.Manifest.RowsInvalid != 0 {
		t.Errorf("kept %d rows with %d invalid", n, s.Manifest.RowsInvalid)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	c := newContainer("a", "g", 3)
	c.CPU[1], c.MemPeak[2] = 5, 7
	s := &Set{Manifest: Manifest{Steps: 3, Excluded: map[string]int{}}, Containers: []*Container{c}}
	base := filepath.Join(t.TempDir(), "x")
	if err := s.Save(base); err != nil {
		t.Fatal(err)
	}
	got, err := Load(base)
	if err != nil {
		t.Fatal(err)
	}
	g := got.Containers[0]
	if g.CPU[1] != 5 || g.MemPeak[2] != 7 || g.CPU[0] == g.CPU[0] {
		t.Errorf("round trip lost data: %+v", g)
	}
	if err := os.Truncate(base+".f32", 20); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(base); err == nil {
		t.Error("a truncated series file must not load")
	}
}

func TestHalvesAreBalanced(t *testing.T) {
	n := 0
	for i := range 10000 {
		n += Half(fmt.Sprintf("app_%d", i))
	}
	if n < 4800 || n > 5200 {
		t.Errorf("%d of 10000 in one half", n)
	}
}
