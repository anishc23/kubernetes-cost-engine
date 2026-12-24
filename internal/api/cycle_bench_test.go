package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"k8s.io/client-go/kubernetes/fake"

	"github.com/anishc23/k8s-cost-optimizer/internal/cost"
	"github.com/anishc23/k8s-cost-optimizer/internal/kube"
	"github.com/anishc23/k8s-cost-optimizer/internal/metrics"
	"github.com/anishc23/k8s-cost-optimizer/internal/model"
	"github.com/anishc23/k8s-cost-optimizer/internal/promapi"
	"github.com/anishc23/k8s-cost-optimizer/internal/recommender"
)

// BenchmarkCycle measures a complete analysis cycle as the optimizer runs it:
// discovery, three range queries per container over HTTP with 7 days of
// one-minute samples each, recommendation and pricing.
//
// The Prometheus stand-in answers instantly from memory, so the time is the
// optimizer's own cost. Query latency on a real server comes on top; see
// docs/performance.md.
func BenchmarkCycle(b *testing.B) {
	var body strings.Builder
	start := time.Now().Add(-7 * 24 * time.Hour).Unix()
	body.WriteString(`{"status":"success","data":{"resultType":"matrix","result":[{"metric":{},"values":[`)
	for i := range 10080 {
		if i > 0 {
			body.WriteByte(',')
		}
		fmt.Fprintf(&body, `[%d,"%.6f"]`, start+int64(i)*60, 100+50*float64(i%97)/97)
	}
	body.WriteString(`]}]}}`)
	payload := []byte(body.String())
	var queries atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		queries.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	for _, n := range []int{10, 100, 1000, 10000} {
		b.Run(fmt.Sprintf("workloads=%d", n), func(b *testing.B) {
			objs := []runtimeObject{ns("app")}
			for i := range n {
				name := fmt.Sprintf("svc%d", i)
				objs = append(objs, deployment("app", name, 1, "1", "1Gi"), healthyPod("app", name))
			}
			disc := kube.NewClientWithInterface(fake.NewSimpleClientset(objs...), kube.DefaultOptions(), quiet(), nil)
			client, err := promapi.NewClient(promapi.Config{Address: srv.URL}, quiet(), nil)
			if err != nil {
				b.Fatal(err)
			}
			eng, err := recommender.NewEngine(recommender.DefaultPolicy())
			if err != nil {
				b.Fatal(err)
			}
			est, err := cost.NewEstimator(cost.DefaultModel())
			if err != nil {
				b.Fatal(err)
			}
			svc := NewService(disc, client, eng, est, Options{Concurrency: 8, QueryStep: time.Minute}, quiet(), nil)

			var m runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&m)
			before, gcs, pause := m.HeapAlloc, m.NumGC, m.PauseTotalNs
			queries.Store(0)
			// The heap is sampled while cycles run: its peak is what a memory limit
			// has to accommodate.
			var peak atomic.Uint64
			stop := make(chan struct{})
			go func() {
				var s runtime.MemStats
				for {
					select {
					case <-stop:
						return
					case <-time.After(20 * time.Millisecond):
						runtime.ReadMemStats(&s)
						peak.Store(max(peak.Load(), s.HeapAlloc))
					}
				}
			}()
			b.ResetTimer()
			for range b.N {
				if err := svc.Analyze(context.Background()); err != nil {
					b.Fatal(err)
				}
			}
			b.StopTimer()
			close(stop)
			runtime.ReadMemStats(&m)
			b.ReportMetric(float64(int64(peak.Load())-int64(before))/1e6, "peak-MB")
			b.ReportMetric(float64(m.NumGC-gcs)/float64(b.N), "GCs/op")
			b.ReportMetric(float64(m.PauseTotalNs-pause)/float64(b.N)/1e6, "GC-pause-ms/op")
			b.ReportMetric(float64(queries.Load())/float64(b.N), "queries/op")
			// What stays allocated between cycles, which is most of the time.
			runtime.GC()
			runtime.ReadMemStats(&m)
			b.ReportMetric(float64(int64(m.HeapAlloc)-int64(before))/1e6, "retained-MB")
			if len(svc.Snapshot().Recommendations) != n {
				b.Fatal("cycle did not cover every workload")
			}
			runtime.KeepAlive(svc)
		})
	}
}

// BenchmarkAPI measures request latency against a snapshot of the given size.
func BenchmarkAPI(b *testing.B) {
	for _, n := range []int{100, 10000} {
		eng, err := recommender.NewEngine(recommender.DefaultPolicy())
		if err != nil {
			b.Fatal(err)
		}
		est, err := cost.NewEstimator(cost.DefaultModel())
		if err != nil {
			b.Fatal(err)
		}
		svc := NewService(nil, nil, eng, est, Options{}, quiet(), nil)
		src := newFakeSource(100, 128<<20)
		cpu, _ := src.CPUUsage(context.Background(), promapi.Query{})
		mem, _ := src.MemoryUsage(context.Background(), promapi.Query{})
		var recs []model.WorkloadRecommendation
		for i := range n {
			r := eng.Recommend(model.Workload{Namespace: "app", Name: fmt.Sprintf("svc%d", i), Kind: model.KindDeployment, Replicas: 2,
				Containers: []model.Container{{Name: "app", Declared: model.ResourceRequests{CPURequest: 1000, MemoryRequest: 1 << 30}, CPU: cpu, Memory: mem}},
				Evidence:   map[string]model.RestartEvidence{"app": {}}})
			est.Estimate(&r)
			recs = append(recs, r)
		}
		svc.snapshot = Snapshot{Ready: true, GeneratedAt: time.Now(), Recommendations: recs, Summary: cost.Summarize(recs, "m")}
		h := NewServer(svc, quiet(), metrics.New(), nil, BuildInfo{}).Handler()
		for _, route := range []string{"summary", "recommendations", fmt.Sprintf("recommendations/app/svc%d", n-1)} {
			b.Run(fmt.Sprintf("workloads=%d/%s", n, strings.SplitN(route, "/app", 2)[0]+map[bool]string{true: "-one"}[strings.Contains(route, "/app")]), func(b *testing.B) {
				for b.Loop() {
					w := httptest.NewRecorder()
					h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/"+route, nil))
					if w.Code != http.StatusOK {
						b.Fatal(w.Code)
					}
				}
			})
		}
	}
}
