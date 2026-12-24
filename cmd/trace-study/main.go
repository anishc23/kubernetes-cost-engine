// Command trace-study evaluates the recommendation engine and its baselines on
// normalised production traces, writing one row per container, resource and
// evaluation split.
package main

import (
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/anishc23/k8s-cost-optimizer/internal/trace"
	"github.com/anishc23/k8s-cost-optimizer/internal/tracestudy"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "trace-study: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	in := flag.String("traces", "data/traces", "directory of normalised traces")
	out := flag.String("out", "experiments/results/traces", "directory to write results into")
	flag.Parse()
	names := flag.Args()
	if len(names) == 0 {
		names = []string{"google-2011", "alibaba-2018"}
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		return err
	}
	for _, name := range names {
		set, err := trace.Load(filepath.Join(*in, name))
		if err != nil {
			return err
		}
		rows, err := tracestudy.Run(set)
		if err != nil {
			return err
		}
		base := filepath.Join(*out, name)
		if err := writeGz(base+".csv.gz", func(w io.Writer) error { return tracestudy.WriteCSV(w, rows) }); err != nil {
			return err
		}
		replicas := tracestudy.Replicas(set)
		if err := writeGz(base+".replicas.csv.gz", func(w io.Writer) error { return tracestudy.WriteReplicaCSV(w, replicas) }); err != nil {
			return err
		}
		if err := writeJSON(base+".provenance.json", set.Manifest); err != nil {
			return err
		}
		if err := writeJSON(base+".margins.json", tracestudy.Margins(rows)); err != nil {
			return err
		}
		drift := tracestudy.Drift(set)
		if err := writeGz(base+".drift.csv.gz", func(w io.Writer) error { return tracestudy.WriteDriftCSV(w, drift) }); err != nil {
			return err
		}
		if err := writeJSON(base+".packing.json", tracestudy.Packing(set, rows)); err != nil {
			return err
		}
		fmt.Printf("%s: %d containers, %d rows, %d replica rows\n", name, len(set.Containers), len(rows), len(replicas))
	}
	return nil
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

// writeGz writes a gzip file whose bytes depend only on its content.
func writeGz(path string, fn func(io.Writer) error) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(f)
	if err := fn(gz); err != nil {
		f.Close()
		return err
	}
	if err := gz.Close(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
