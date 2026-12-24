//go:build e2e

package e2e

import (
	"net/http"
	"os"
	"os/exec"
	"testing"
	"time"
)

// TestSurvivesPrometheusOutage takes Prometheus away and brings it back. During the
// outage the optimizer must say it is not ready, stay alive, and go on serving the last
// good analysis; afterwards it must recover by itself.
//
// Prometheus loses its history when it restarts here, so this runs after everything
// that needs history (make e2e-recovery).
func TestSurvivesPrometheusOutage(t *testing.T) {
	if os.Getenv("E2E_OUTAGE") == "" {
		t.Skip("set E2E_OUTAGE=1; this destroys the cluster's usage history")
	}
	scale := func(replicas string) {
		t.Helper()
		if out, err := exec.Command("kubectl", "-n", "monitoring", "scale", "deploy/prometheus", "--replicas="+replicas).CombinedOutput(); err != nil {
			t.Fatalf("scale prometheus to %s: %v\n%s", replicas, err, out)
		}
	}
	type summary struct {
		GeneratedAt time.Time `json:"generated_at"`
		Summary     struct {
			Workloads int `json:"workloads"`
		} `json:"summary"`
	}
	await := func(what string, limit time.Duration, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(limit); !ok(); time.Sleep(3 * time.Second) {
			if time.Now().After(deadline) {
				t.Fatalf("%s did not happen within %v", what, limit)
			}
		}
	}

	var before summary
	getJSON(t, apiBase()+"/api/v1/summary", &before)
	if before.Summary.Workloads == 0 {
		t.Fatal("nothing analysed before the outage")
	}

	scale("0")
	t.Cleanup(func() { scale("1") })
	await("not ready", 2*time.Minute, func() bool { return getJSON(t, apiBase()+"/readyz", nil) == http.StatusServiceUnavailable })

	// Longer than the one-minute interval, so at least one cycle fails completely.
	time.Sleep(100 * time.Second)
	if code := getJSON(t, apiBase()+"/healthz", nil); code != http.StatusOK {
		t.Errorf("/healthz = %d during the outage; Kubernetes would restart a healthy process", code)
	}
	var during summary
	getJSON(t, apiBase()+"/api/v1/summary", &during)
	if during.Summary.Workloads != before.Summary.Workloads {
		t.Errorf("the outage changed the result from %d to %d workloads", before.Summary.Workloads, during.Summary.Workloads)
	}

	scale("1")
	restored := time.Now()
	await("recovery", 4*time.Minute, func() bool {
		var after summary
		return getJSON(t, apiBase()+"/readyz", nil) == http.StatusOK &&
			getJSON(t, apiBase()+"/api/v1/summary", &after) == http.StatusOK && after.GeneratedAt.After(restored)
	})
	t.Logf("recovered %v after Prometheus was restored", time.Since(restored).Round(time.Second))
}
