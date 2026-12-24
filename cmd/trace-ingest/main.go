// Command trace-ingest converts a downloaded production trace into the normalised
// form that trace-study reads. See scripts/fetch-traces.sh and
// research/datasets.md.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/anishc23/k8s-cost-optimizer/internal/trace"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "trace-ingest: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	dataset := flag.String("dataset", "", "google-2011 or alibaba-2018 (required)")
	raw := flag.String("raw", "data/raw", "directory holding the downloaded traces")
	out := flag.String("out", "data/traces", "directory to write the normalised trace into")
	days := flag.Int("days", 0, "days to ingest (default: 14 for Google, 8 for Alibaba)")
	perGroup := flag.Int("max-per-group", 4, "containers kept per job or app")
	coverage := flag.Float64("min-coverage", 0.95, "fraction of 5-minute steps that must be observed")
	flag.Parse()

	start := time.Now()
	dir := filepath.Join(*raw, *dataset)
	var set *trace.Set
	var err error
	switch *dataset {
	case "google-2011":
		if *days == 0 {
			*days = 14
		}
		set, err = trace.IngestGoogle(trace.GoogleOptions{Dir: dir, Days: *days, MaxPerGroup: *perGroup, MinCoverage: *coverage})
	case "alibaba-2018":
		if *days == 0 {
			*days = 8
		}
		set, err = trace.IngestAlibaba(trace.AlibabaOptions{Dir: dir, Days: *days, MaxPerGroup: *perGroup, MinCoverage: *coverage})
	default:
		flag.Usage()
		return fmt.Errorf("unknown dataset %q", *dataset)
	}
	if err != nil {
		return err
	}
	if err := set.Save(filepath.Join(*out, *dataset)); err != nil {
		return err
	}
	m := set.Manifest
	m.Inputs = nil // hundreds of entries; they are in the saved manifest
	b, _ := json.MarshalIndent(m, "", "  ")
	fmt.Printf("%s\ningested in %s\n", b, time.Since(start).Round(time.Second))
	return nil
}
