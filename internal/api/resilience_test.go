package api

import (
	"context"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/anishc23/k8s-cost-optimizer/internal/apply"
	"github.com/anishc23/k8s-cost-optimizer/internal/cost"
	"github.com/anishc23/k8s-cost-optimizer/internal/kube"
	"github.com/anishc23/k8s-cost-optimizer/internal/recommender"
)

// docs/failure-modes.md promises that an unreachable Prometheus leaves the last
// good snapshot in place. A cycle in which every workload fails must not publish
// an empty one: that would report a cluster with nothing in it.
func TestTotalSourceFailureKeepsPreviousSnapshot(t *testing.T) {
	src := newFakeSource(100, 128<<20)
	svc := newTestService(t, []runtimeObject{
		ns("demo"),
		deployment("demo", "a", 1, "500m", "512Mi"), healthyPod("demo", "a"),
	}, src, testPolicy())

	if err := svc.Analyze(context.Background()); err != nil {
		t.Fatal(err)
	}
	good := svc.Snapshot()
	if len(good.Recommendations) != 1 {
		t.Fatalf("setup: want 1 recommendation, got %d", len(good.Recommendations))
	}

	src.failCPU = true
	if err := svc.Analyze(context.Background()); err == nil {
		t.Error("a cycle that analysed nothing must report failure")
	}
	after := svc.Snapshot()
	if len(after.Recommendations) != 1 || !after.GeneratedAt.Equal(good.GeneratedAt) {
		t.Errorf("previous snapshot was replaced: %d recommendations, generated %s",
			len(after.Recommendations), after.GeneratedAt)
	}
}

// A snapshot lives until the next cycle. Raw series in it would cost
// 2 x samples x 32 B per container for the whole interval, for data nothing reads.
func TestSnapshotDoesNotRetainUsageSeries(t *testing.T) {
	svc := newTestService(t, []runtimeObject{
		ns("demo"),
		deployment("demo", "a", 1, "500m", "512Mi"), healthyPod("demo", "a"),
	}, newFakeSource(100, 128<<20), testPolicy())
	if err := svc.Analyze(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, w := range svc.Snapshot().Workloads {
		for _, c := range w.Containers {
			if n := c.CPU.Len() + c.Memory.Len(); n != 0 {
				t.Errorf("%s/%s retains %d raw samples", w.Key(), c.Name, n)
			}
		}
	}
}

// End to end through discovery, engine and controller: only the labelled
// workload changes, and it changes by no more than the configured step.
func TestApplyModeChangesOnlyOptedInWorkloads(t *testing.T) {
	in := deployment("demo", "in", 1, "1", "1Gi")
	in.Labels = map[string]string{apply.OptInLabel: apply.OptInValue}
	cs := fake.NewSimpleClientset(ns("demo"), in, healthyPod("demo", "in"),
		deployment("demo", "out", 1, "1", "1Gi"), healthyPod("demo", "out"))
	disc := kube.NewClientWithInterface(cs, kube.DefaultOptions(), quiet(), nil)
	eng, err := recommender.NewEngine(testPolicy())
	if err != nil {
		t.Fatal(err)
	}
	est, err := cost.NewEstimator(cost.DefaultModel())
	if err != nil {
		t.Fatal(err)
	}
	ctl := apply.New(disc, apply.Options{MaxDecreaseFraction: 0.5, MaxPerCycle: 5, Cooldown: time.Hour}, quiet(), nil)
	svc := NewService(disc, newFakeSource(100, 128<<20), eng, est, Options{Applier: ctl}, quiet(), nil)

	cpuOf := func(name string) int64 {
		d, err := cs.AppsV1().Deployments("demo").Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return d.Spec.Template.Spec.Containers[0].Resources.Requests.Cpu().MilliValue()
	}
	if err := svc.Analyze(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := cpuOf("in"); got != 500 {
		t.Errorf("opted-in workload at %dm, want 500m (the step bound)", got)
	}
	if got := cpuOf("out"); got != 1000 {
		t.Errorf("workload without the label was changed to %dm", got)
	}
	// The next cycle falls inside the cooldown.
	if err := svc.Analyze(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := cpuOf("in"); got != 500 {
		t.Errorf("changed again during cooldown, to %dm", got)
	}
}
