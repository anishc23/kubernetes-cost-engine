package kube

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/anishc23/k8s-cost-optimizer/internal/apply"
	"github.com/anishc23/k8s-cost-optimizer/internal/model"
)

func cpuDecrease() model.WorkloadRecommendation {
	return model.WorkloadRecommendation{
		Namespace: "app", Name: "api", Kind: model.KindDeployment, PolicyID: "p1",
		Containers: []model.ContainerRecommendation{{
			Container: "app",
			CPU:       model.ResourceRecommendation{Decision: model.DecisionDecrease, Target: 500},
		}},
	}
}

// The version analysed must travel with the patch: it is what makes the API
// server refuse to overwrite an edit made since.
func TestPatchIsConditionalOnTheAnalysedVersion(t *testing.T) {
	b, err := buildResourcePatch(model.Workload{ResourceVersion: "42"}, cpuDecrease(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var p struct {
		Metadata struct {
			ResourceVersion string            `json:"resourceVersion"`
			Annotations     map[string]string `json:"annotations"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	if p.Metadata.ResourceVersion != "42" || p.Metadata.Annotations[policyIDAnnotation] != "p1" {
		t.Errorf("metadata = %+v", p.Metadata)
	}
}

func TestPatchReportsConflicts(t *testing.T) {
	cs := fake.NewSimpleClientset()
	cs.PrependReactor("patch", "deployments", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewConflict(schema.GroupResource{Resource: "deployments"}, "api", errors.New("modified"))
	})
	c := NewClientWithInterface(cs, DefaultOptions(), quiet(), nil)
	if err := c.Patch(context.Background(), model.Workload{}, cpuDecrease(), false); !errors.Is(err, apply.ErrConflict) {
		t.Errorf("err = %v, want ErrConflict", err)
	}
}

// The cooldown survives a restart because its timestamp is read back from the
// workload rather than remembered in memory.
func TestDiscoveryReadsBackLastApplied(t *testing.T) {
	cs := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "app"}}, deployment("app", "api", 1, "2", "4Gi"))
	c := NewClientWithInterface(cs, DefaultOptions(), quiet(), nil)
	if err := c.Patch(context.Background(), model.Workload{}, cpuDecrease(), false); err != nil {
		t.Fatal(err)
	}
	ws, err := c.Discover(context.Background())
	if err != nil || len(ws) != 1 {
		t.Fatalf("workloads=%d err=%v", len(ws), err)
	}
	if ws[0].LastApplied == nil || time.Since(*ws[0].LastApplied) > time.Minute {
		t.Errorf("LastApplied = %v", ws[0].LastApplied)
	}
}
