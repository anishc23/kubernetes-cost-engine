// Command live is the workload side of the live experiment described in
// research/live_protocol.md. scripts/live_experiment.py runs it.
//
//	live serve            HTTP server burning a fixed amount of CPU per request
//	live load -url ...    open-loop load, prints one JSON result
//	live burn             use all CPU available
//	live alloc -mib N     touch N MiB and hold them
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"runtime"
	"sort"
	"sync"
	"time"
)

const workPerRequest = 5 * time.Millisecond

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: live serve|load|burn|alloc")
		os.Exit(2)
	}
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	url := fs.String("url", "http://subject:8080", "server to load")
	rate := fs.Float64("rate", 80, "average requests per second")
	bursty := fs.Bool("bursty", false, "concentrate load in 1 s bursts every 5 s")
	duration := fs.Duration("for", 20*time.Second, "measured time")
	warmup := fs.Duration("warmup", 3*time.Second, "time before measuring")
	seed := fs.Uint64("seed", 1, "arrival seed")
	mib := fs.Int("mib", 200, "MiB to hold")
	_ = fs.Parse(os.Args[2:])

	var err error
	switch os.Args[1] {
	case "serve":
		err = serve()
	case "load":
		err = load(*url, *rate, *bursty, *warmup, *duration, *seed)
	case "burn":
		for range runtime.NumCPU() {
			go func() {
				for {
				}
			}()
		}
		select {}
	case "alloc":
		hold := make([]byte, *mib<<20)
		for i := 0; i < len(hold); i += 4096 {
			hold[i] = 1
		}
		time.Sleep(20 * time.Second)
		runtime.KeepAlive(hold)
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "live:", err)
		os.Exit(1)
	}
}

func serve() error {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /work", func(_ http.ResponseWriter, r *http.Request) {
		// Thread CPU time, not wall time: a request costs the same however long the
		// scheduler makes it wait.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		// Stopping when the client gives up keeps one run's backlog out of the next.
		for start := threadCPU(); threadCPU()-start < workPerRequest && r.Context().Err() == nil; {
			for range 2000 {
				sink++
			}
		}
	})
	mux.HandleFunc("GET /cpu", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, "%.6f", processCPU().Seconds())
	})
	return http.ListenAndServe(":8080", mux)
}

// sink keeps the busy loop from being removed. Races on it are harmless.
var sink uint64

type result struct {
	Sent     int     `json:"sent"`
	P50      float64 `json:"p50_ms"`
	P99      float64 `json:"p99_ms"`
	Within   float64 `json:"within_100ms"`
	CPUMilli float64 `json:"cpu_milli"`
	Errors   int     `json:"errors"`
}

// load sends requests at times drawn in advance and measures each from the moment it
// was due, so that time spent queueing behind a slow server is counted.
func load(url string, rate float64, bursty bool, warmup, duration time.Duration, seed uint64) error {
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 2000, MaxConnsPerHost: 2000}}
	rng := rand.New(rand.NewPCG(seed, 99))
	// Bursts last a fifth of the time at three times the base rate, so the base is
	// rate / 1.4 for the average to stay the same.
	intensity := func(t time.Duration) float64 {
		if !bursty {
			return rate
		}
		if t%(5*time.Second) < time.Second {
			return 3 * rate / 1.4
		}
		return rate / 1.4
	}
	var arrivals []time.Duration
	peak := rate
	if bursty {
		peak = 3 * rate / 1.4
	}
	for t := time.Duration(0); t < warmup+duration; {
		t += time.Duration(rng.ExpFloat64() / peak * float64(time.Second))
		if rng.Float64() < intensity(t)/peak {
			arrivals = append(arrivals, t)
		}
	}

	cpu := func() float64 {
		resp, err := client.Get(url + "/cpu")
		if err != nil {
			return 0
		}
		defer resp.Body.Close()
		var v float64
		_, _ = fmt.Fscan(resp.Body, &v)
		return v
	}
	latencies := make([]time.Duration, len(arrivals))
	failed := make([]bool, len(arrivals))
	var wg sync.WaitGroup
	start := time.Now()
	var cpuBefore, cpuAfter float64
	var measured [2]time.Time
	var probes sync.WaitGroup
	for i, at := range []time.Duration{warmup, warmup + duration} {
		probes.Add(1)
		go func() {
			defer probes.Done()
			time.Sleep(time.Until(start.Add(at)))
			v := cpu()
			measured[i] = time.Now()
			if i == 0 {
				cpuBefore = v
			} else {
				cpuAfter = v
			}
		}()
	}
	for i, at := range arrivals {
		time.Sleep(time.Until(start.Add(at)))
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, url+"/work", nil)
			resp, err := client.Do(req)
			if err != nil {
				failed[i] = true
			} else {
				_, _ = io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}
			latencies[i] = time.Since(start.Add(at))
		}()
	}
	wg.Wait()
	probes.Wait()

	var kept []float64
	r := result{}
	for i, at := range arrivals {
		if at < warmup {
			continue
		}
		r.Sent++
		ms := float64(latencies[i]) / 1e6
		if failed[i] {
			r.Errors++
		} else if ms <= 100 {
			r.Within++
		}
		kept = append(kept, ms)
	}
	if r.Sent == 0 {
		return fmt.Errorf("no requests were due in the measured period")
	}
	sort.Float64s(kept)
	r.P50, r.P99 = kept[len(kept)/2], kept[len(kept)*99/100]
	r.Within /= float64(r.Sent)
	r.CPUMilli = (cpuAfter - cpuBefore) / measured[1].Sub(measured[0]).Seconds() * 1000
	return json.NewEncoder(os.Stdout).Encode(r)
}
