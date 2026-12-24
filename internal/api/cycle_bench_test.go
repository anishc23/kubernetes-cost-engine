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

	for _, n := range []int{10, 100, 1000} {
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
			before := m.HeapAlloc
			queries.Store(0)
			b.ResetTimer()
			for range b.N {
				if err := svc.Analyze(context.Background()); err != nil {
					b.Fatal(err)
				}
			}
			b.StopTimer()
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
