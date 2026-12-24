// Command prombench measures the optimizer's queries against a real Prometheus.
//
//	prombench generate > data.om   # 7 days of cAdvisor-like series, OpenMetrics
//	prombench run -url http://...  # latency of the production queries
//
// scripts/bench-prometheus.sh runs both ends. The generated data also contains
// the envelope over pods precomputed, as a recording rule would store it, to
// measure what such a rule would save.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"os"
	"sort"
	"sync"
	"time"

	api "github.com/prometheus/client_golang/api"
	promv1 "github.com/prometheus/client_golang/api/prometheus/v1"

	"github.com/anishc23/k8s-cost-optimizer/internal/kube"
	"github.com/anishc23/k8s-cost-optimizer/internal/model"
	"github.com/anishc23/k8s-cost-optimizer/internal/promapi"
)

const (
	workloads = 100
	pods      = 3
	window    = 7 * 24 * time.Hour
	step      = time.Minute
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: prombench generate|run")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "generate":
		err = generate(os.Stdout)
	case "run":
		fs := flag.NewFlagSet("run", flag.ExitOnError)
		url := fs.String("url", "http://localhost:19090", "Prometheus address")
		end := fs.Int64("end", 0, "unix time the data ends at")
		_ = fs.Parse(os.Args[2:])
		err = run(*url, time.Unix(*end, 0))
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "prombench:", err)
		os.Exit(1)
	}
}

func podName(w, p int) string { return fmt.Sprintf("svc%d-5d9c7b8f6d-abcd%d", w, p) }

func generate(out io.Writer) error {
	w := bufio.NewWriterSize(out, 1<<20)
	end := time.Now().Truncate(step)
	rng := rand.New(rand.NewPCG(1, 2))
	each := func(fn func(wl, p int, labels string)) {
		for wl := range workloads {
			for p := range pods {
				fn(wl, p, fmt.Sprintf(`{namespace="app",pod="%s",container="app"}`, podName(wl, p)))
			}
		}
	}
	n := int(window / step)
	at := func(i int) int64 { return end.Add(-window + time.Duration(i)*step).Unix() }
	fmt.Fprintln(w, "# TYPE container_cpu_usage_seconds counter")
	each(func(_, _ int, labels string) {
		total := 0.0
		for i := range n {
			total += 60 * (0.1 + 0.2*rng.Float64())
			fmt.Fprintf(w, "container_cpu_usage_seconds_total%s %.3f %d\n", labels, total, at(i))
		}
	})
	fmt.Fprintln(w, "# TYPE container_memory_working_set_bytes gauge")
	each(func(_, _ int, labels string) {
		for i := range n {
			fmt.Fprintf(w, "container_memory_working_set_bytes%s %d %d\n", labels, 200<<20+rng.IntN(50<<20), at(i))
		}
	})
	fmt.Fprintln(w, "# TYPE workload_cpu_milli gauge")
	for wl := range workloads {
		for i := range n {
			fmt.Fprintf(w, "workload_cpu_milli{namespace=\"app\",workload=\"svc%d\"} %.3f %d\n", wl, 250+50*rng.Float64(), at(i))
		}
	}
	fmt.Fprintln(w, "# EOF")
	return w.Flush()
}

func run(url string, end time.Time) error {
	client, err := promapi.NewClient(promapi.Config{Address: url, Step: step}, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		return err
	}
	raw, err := api.NewClient(api.Config{Address: url})
	if err != nil {
		return err
	}
	rawAPI := promv1.NewAPI(raw)
	query := func(wl int) promapi.Query {
		w := model.Workload{Name: fmt.Sprintf("svc%d", wl), Kind: model.KindDeployment}
		return promapi.Query{Namespace: "app", PodRegex: kube.PodRegexFor(w), Container: "app", Window: window, Step: step, End: end}
	}
	check := func(s model.Series, err error) error {
		if err == nil && s.Len() < 10000 {
			err = fmt.Errorf("only %d samples returned", s.Len())
		}
		return err
	}
	kinds := []struct {
		name string
		fn   func(ctx context.Context, wl int) error
	}{
		{"cpu", func(ctx context.Context, wl int) error { return check(client.CPUUsage(ctx, query(wl))) }},
		{"memory", func(ctx context.Context, wl int) error { return check(client.MemoryUsage(ctx, query(wl))) }},
		{"cpu, recorded", func(ctx context.Context, wl int) error {
			_, _, err := rawAPI.QueryRange(ctx, fmt.Sprintf(`workload_cpu_milli{namespace="app",workload="svc%d"}`, wl),
				promv1.Range{Start: end.Add(-window), End: end, Step: step})
			return err
		}},
	}
	fmt.Printf("%-16s %11s %9s %9s %9s\n", "query", "concurrency", "p50", "p99", "per sec")
	for _, k := range kinds {
		for _, concurrency := range []int{1, 8, 32} {
			lat, elapsed, err := load(concurrency, 3*workloads, k.fn)
			if err != nil {
				return fmt.Errorf("%s: %w", k.name, err)
			}
			q := func(p float64) time.Duration { return lat[int(p*float64(len(lat)-1))].Round(100 * time.Microsecond) }
			fmt.Printf("%-16s %11d %9s %9s %9.0f\n", k.name, concurrency, q(0.5), q(0.99), float64(len(lat))/elapsed.Seconds())
		}
	}
	return nil
}

func load(concurrency, n int, fn func(context.Context, int) error) ([]time.Duration, time.Duration, error) {
	var mu sync.Mutex
	var lat []time.Duration
	var firstErr error
	next := make(chan int)
	var wg sync.WaitGroup
	start := time.Now()
	for range concurrency {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				t := time.Now()
				err := fn(context.Background(), i%workloads)
				mu.Lock()
				lat = append(lat, time.Since(t))
				if err != nil && firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
			}
		}()
	}
	for i := range n {
		next <- i
	}
	close(next)
	wg.Wait()
	elapsed := time.Since(start)
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	return lat, elapsed, firstErr
}
