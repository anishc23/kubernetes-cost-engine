package trace

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
)

const (
	// The trace gives CPU in hundredths of a core and memory as a percentage of
	// the largest machine. The latter's size is not published; the nominal value
	// only has to keep results clear of the engine's rounding.
	alibabaMachineBytes = 512 << 30
	alibabaMachineMilli = 96_000
	alibabaStartSeconds = 86_400 // container usage starts on the second day
)

// AlibabaOptions configures ingestion of cluster-trace-v2018.
type AlibabaOptions struct {
	Dir         string // holds container_meta.tar.gz and chunks/
	Days        int
	MaxPerGroup int
	MinCoverage float64
}

// IngestAlibaba builds usage histories from a prefix of container_usage.
//
// The file is a concatenation of passes over all containers, each pass holding a
// small sample of every container's rows, so a prefix is a sparser sample of
// every container rather than a complete record of a few.
func IngestAlibaba(o AlibabaOptions) (*Set, error) {
	steps := o.Days * 288
	s := &Set{Manifest: Manifest{
		Dataset: "alibaba-2018", Source: "Alibaba cluster-trace-v2018 (container_usage prefix)",
		Licence: "research and study use", UsageCapped: true,
		Steps: steps, MinCoverage: o.MinCoverage, MaxPerGroup: o.MaxPerGroup,
		Inputs: map[string]string{}, Excluded: map[string]int{},
	}}
	selected, err := s.alibabaSelection(filepath.Join(o.Dir, "container_meta.tar.gz"), o, steps)
	if err != nil {
		return nil, err
	}

	chunks, err := filepath.Glob(filepath.Join(o.Dir, "chunks", "[0-9][0-9][0-9][0-9]"))
	if err != nil {
		return nil, err
	}
	if len(chunks) == 0 {
		return nil, fmt.Errorf("no usage chunks under %s", o.Dir)
	}
	sort.Strings(chunks)
	h := sha256.New()
	in := io.TeeReader(&fileChain{paths: chunks}, h)

	blocks := make(chan []byte, 8)
	var wg sync.WaitGroup
	for range max(1, runtime.NumCPU()-3) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for b := range blocks {
				s.alibabaRows(b, selected, steps)
			}
		}()
	}
	err = splitTarGz(in, blocks)
	close(blocks)
	wg.Wait()
	if err != nil {
		return nil, err
	}
	s.Manifest.Inputs[fmt.Sprintf("container_usage.tar.gz (first %d chunks of 64 MiB)", len(chunks))] = hex.EncodeToString(h.Sum(nil))

	for _, a := range selected {
		s.Containers = append(s.Containers, a.finish())
	}
	s.finish()
	return s, nil
}

func (s *Set) alibabaSelection(path string, o AlibabaOptions, steps int) (map[string]*accumulator, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := sha256.New()
	gz, err := gzip.NewReader(io.TeeReader(f, h))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	if _, err := tr.Next(); err != nil {
		return nil, err
	}
	type meta struct {
		id, app           string
		request, lim, mem float64
	}
	seen := map[string]bool{}
	byApp := map[string][]meta{}
	sc := bufio.NewScanner(tr)
	for sc.Scan() {
		p := bytes.Split(sc.Bytes(), []byte{','})
		if len(p) < 8 {
			return nil, fmt.Errorf("container_meta: unexpected row %q", sc.Text())
		}
		m := meta{string(p[0]), string(p[3]), parseFloat(p[5]), parseFloat(p[6]), parseFloat(p[7])}
		// Containers have one row per event; request and size never vary.
		if seen[m.id] {
			continue
		}
		seen[m.id] = true
		switch {
		case !(m.request > 0) || !(m.mem > 0):
			s.Manifest.Excluded["no request"]++
		case m.request != m.lim:
			// Utilisation is a percentage, and the schema does not say of which.
			// Where request and limit agree the question does not arise.
			s.Manifest.Excluded["request differs from limit"]++
		default:
			byApp[m.app] = append(byApp[m.app], m)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if _, err := io.Copy(io.Discard, io.TeeReader(f, h)); err != nil {
		return nil, err
	}
	s.Manifest.Inputs["container_meta.tar.gz"] = hex.EncodeToString(h.Sum(nil))

	out := map[string]*accumulator{}
	for app, ms := range byApp {
		sort.Slice(ms, func(i, j int) bool { return order(ms[i].id) < order(ms[j].id) })
		if len(ms) > o.MaxPerGroup {
			s.Manifest.Excluded["group limit"] += len(ms) - o.MaxPerGroup
			ms = ms[:o.MaxPerGroup]
		}
		for _, m := range ms {
			c := newContainer(m.id, app, steps)
			c.CPURequest = m.request * 10
			c.MemRequest = m.mem / 100 * alibabaMachineBytes
			out[m.id] = &accumulator{c: c, weight: make([]float32, steps)}
		}
	}
	return out, nil
}

// alibabaRows parses a block of complete lines. Consecutive rows usually belong
// to the same container, so the lookup is repeated only when it changes.
func (s *Set) alibabaRows(block []byte, selected map[string]*accumulator, steps int) {
	var read, kept, bad int64
	var id []byte
	var a *accumulator
	fields := make([][]byte, 0, 12)
	for len(block) > 0 {
		i := bytes.IndexByte(block, '\n')
		line := block
		if i < 0 {
			block = nil
		} else {
			line, block = block[:i], block[i+1:]
		}
		read++
		fields = splitFields(line, fields[:0])
		if len(fields) < 5 {
			bad++
			continue
		}
		if !bytes.Equal(fields[0], id) {
			id = fields[0]
			a = selected[string(id)]
		}
		if a == nil {
			continue
		}
		t, err1 := strconv.ParseFloat(string(fields[2]), 64)
		cpu, err2 := strconv.ParseFloat(string(fields[3]), 64)
		mem, err3 := strconv.ParseFloat(string(fields[4]), 64)
		// The documentation marks invalid readings as -1 or 101.
		if err1 != nil || err2 != nil || err3 != nil || cpu < 0 || cpu > 100 || mem < 0 || mem > 100 {
			bad++
			continue
		}
		step := int((t - alibabaStartSeconds) / Step.Seconds())
		if t < alibabaStartSeconds || step >= steps {
			continue
		}
		cpu *= a.c.CPURequest / 100
		mem *= a.c.MemRequest / 100
		a.add(step, 1, cpu, cpu, mem, mem)
		kept++
	}
	atomic.AddInt64(&s.Manifest.RowsRead, read)
	atomic.AddInt64(&s.Manifest.RowsKept, kept)
	atomic.AddInt64(&s.Manifest.RowsInvalid, bad)
}

// splitTarGz sends the first file of a possibly truncated .tar.gz as blocks of
// whole lines. A truncated stream is expected here and is not an error; the final
// partial line is dropped.
func splitTarGz(r io.Reader, out chan<- []byte) error {
	gz, err := gzip.NewReader(bufio.NewReaderSize(r, 1<<20))
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	if _, err := tr.Next(); err != nil {
		return err
	}
	var rest []byte
	for {
		buf := make([]byte, len(rest)+4<<20)
		n := copy(buf, rest)
		m, err := io.ReadFull(tr, buf[n:])
		buf = buf[:n+m]
		if cut := bytes.LastIndexByte(buf, '\n'); cut >= 0 {
			rest = append([]byte(nil), buf[cut+1:]...)
			out <- buf[:cut]
		} else {
			rest = buf
		}
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil
			}
			return err
		}
	}
}

// fileChain reads files one after another, holding one open at a time.
type fileChain struct {
	paths []string
	cur   *os.File
}

func (c *fileChain) Read(p []byte) (int, error) {
	for {
		if c.cur == nil {
			if len(c.paths) == 0 {
				return 0, io.EOF
			}
			f, err := os.Open(c.paths[0])
			if err != nil {
				return 0, err
			}
			c.cur, c.paths = f, c.paths[1:]
		}
		n, err := c.cur.Read(p)
		if err == io.EOF {
			c.cur.Close()
			c.cur = nil
			err = nil
			if n == 0 {
				continue
			}
		}
		return n, err
	}
}
