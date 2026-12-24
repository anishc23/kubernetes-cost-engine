package metrics

import (
	"bytes"
	"os"
	"regexp"
	"strings"
	"testing"
)

// A panel that queries a metric the optimizer does not export renders blank, and
// nothing else would notice.
func TestDashboardQueriesExistingMetrics(t *testing.T) {
	dashboard, err := os.ReadFile("../../dashboards/k8s-cost-optimizer.json")
	if err != nil {
		t.Fatal(err)
	}
	m := New()
	// Vectors export nothing until used.
	m.RecommendationsGenerated.WithLabelValues("cpu", "x")
	m.PromQueryDuration.WithLabelValues("cpu")
	m.PromQueryErrors.WithLabelValues("cpu", "x")
	m.GatesFired.WithLabelValues("x", "cpu")
	m.ApplyOutcomes.WithLabelValues("applied")
	m.SafetyMargin.WithLabelValues("cpu")
	m.EstimatedNodes.WithLabelValues("current")
	families, err := m.Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	exported := map[string]bool{}
	for _, f := range families {
		exported[f.GetName()] = true
	}
	for _, name := range regexp.MustCompile(`optimizer_[a-z_]+`).FindAllString(string(dashboard), -1) {
		if !exported[name] && !exported[strings.TrimSuffix(name, "_bucket")] {
			t.Errorf("dashboard queries %s, which is not exported", name)
		}
	}
	chart, err := os.ReadFile("../../helm/k8s-cost-optimizer/dashboards/k8s-cost-optimizer.json")
	if err != nil || !bytes.Equal(chart, dashboard) {
		t.Errorf("the chart's copy of the dashboard differs (%v)", err)
	}
}
