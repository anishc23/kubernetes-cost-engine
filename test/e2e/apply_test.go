//go:build e2e

package e2e

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestApplyModeChangesOnlyLabelledWorkloads runs against an optimizer installed
// with apply mode on. It is a separate step (make e2e-apply) because it changes the
// cluster the other tests inspect.
func TestApplyModeChangesOnlyLabelledWorkloads(t *testing.T) {
	if os.Getenv("E2E_APPLY") == "" {
		t.Skip("set E2E_APPLY=1 against an optimizer installed with analysis.apply=true")
	}
	kubectl := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("kubectl", append([]string{"-n", "demo"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("kubectl %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}
	const requests = "jsonpath={.spec.template.spec.containers[0].resources.requests}"
	const limits = "jsonpath={.spec.template.spec.containers[0].resources.limits}"
	const marker = `jsonpath={.metadata.annotations.cost-optimizer\.io/last-applied}`

	before, limitsBefore := kubectl("get", "deploy", "stable-cpu", "-o", requests), kubectl("get", "deploy", "stable-cpu", "-o", limits)
	other := kubectl("get", "deploy", "bursty-cpu", "-o", requests)
	kubectl("label", "deploy", "stable-cpu", "cost-optimizer.io/apply=enabled", "--overwrite")

	deadline := time.Now().Add(readyTimeout)
	for kubectl("get", "deploy", "stable-cpu", "-o", marker) == "" {
		if time.Now().After(deadline) {
			t.Fatalf("labelled workload was never changed; requests %s", before)
		}
		time.Sleep(5 * time.Second)
	}
	after := kubectl("get", "deploy", "stable-cpu", "-o", requests)
	t.Logf("stable-cpu: %s -> %s", before, after)
	if after == before {
		t.Error("the workload was marked as changed but its requests are the same")
	}
	// Declared at 200m and needing far less, it must stop at the 50% step bound.
	if !strings.Contains(after, `"cpu":"100m"`) {
		t.Errorf("CPU should have moved by exactly the maximum step: %s", after)
	}
	if got := kubectl("get", "deploy", "stable-cpu", "-o", limits); got != limitsBefore {
		t.Errorf("limits changed from %s to %s", limitsBefore, got)
	}
	kubectl("rollout", "status", "deploy/stable-cpu", "--timeout=120s")

	// Two more cycles: neither the unlabelled workload nor the one in cooldown
	// may move.
	time.Sleep(130 * time.Second)
	if got := kubectl("get", "deploy", "bursty-cpu", "-o", requests); got != other {
		t.Errorf("unlabelled workload changed from %s to %s", other, got)
	}
	if got := kubectl("get", "deploy", "stable-cpu", "-o", requests); got != after {
		t.Errorf("changed again during the cooldown: %s", got)
	}
}
