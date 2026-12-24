package promapi

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

// A request applies to one pod. Summing usage over a workload's replicas and
// comparing it with that request sizes an N-replica workload at N times its need.
func TestUsageIsPerPodNotSummedAcrossReplicas(t *testing.T) {
	var queries []string
	c, srv, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		queries = append(queries, r.Form.Get("query"))
		_, _ = w.Write([]byte(matrixResponse([]string{"100"}, 1700000000, 60)))
	})
	defer srv.Close()
	q := Query{Namespace: "ns", PodRegex: "^a-.*$", Container: "app", Window: time.Hour, Step: time.Minute}
	if _, err := c.CPUUsage(context.Background(), q); err != nil {
		t.Fatal(err)
	}
	if _, err := c.MemoryUsage(context.Background(), q); err != nil {
		t.Fatal(err)
	}
	for _, s := range queries {
		if !strings.HasPrefix(s, "max(") {
			t.Errorf("query does not take the envelope over pods: %s", s)
		}
	}
}

// regexp.QuoteMeta escapes "." as `\.`, which is not a valid escape inside a
// PromQL double-quoted string. The value must be quoted as a string literal.
func TestSelectorsAreValidPromQLStrings(t *testing.T) {
	var got string
	c, srv, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		got = r.Form.Get("query")
		_, _ = w.Write([]byte(matrixResponse([]string{"100"}, 1700000000, 60)))
	})
	defer srv.Close()
	q := Query{Namespace: "ns", PodRegex: `^api\.v2-[a-z0-9]+$`, Container: "app", Window: time.Hour, Step: time.Minute}
	if _, err := c.MemoryUsage(context.Background(), q); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, `pod=~"^api\\.v2-[a-z0-9]+$"`) {
		t.Errorf("backslash not escaped for PromQL: %s", got)
	}
}

// Dividing by clamp_min(rate(periods), 1) understates throttling for any
// container running fewer than one CFS period per second.
func TestThrottleRatioIsNotClamped(t *testing.T) {
	var got string
	c, srv, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		got = r.Form.Get("query")
		_, _ = w.Write([]byte(matrixResponse([]string{"0.5"}, 1700000000, 60)))
	})
	defer srv.Close()
	if _, _, err := c.Throttling(context.Background(), Query{Namespace: "n", PodRegex: "p", Container: "c", Window: time.Hour, Step: time.Minute}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "clamp_min") {
		t.Errorf("denominator is clamped: %s", got)
	}
}

func TestTransientErrorsAreRetriedAndTimeoutsAreNot(t *testing.T) {
	for _, tc := range []struct {
		name  string
		code  int
		calls int
	}{
		{"rate limited", http.StatusTooManyRequests, maxAttempts},
		{"unavailable", http.StatusServiceUnavailable, maxAttempts},
		{"bad query", http.StatusBadRequest, 1},
		{"unauthorized", http.StatusUnauthorized, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			c, srv, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.WriteHeader(tc.code)
			})
			defer srv.Close()
			c.retryBackoff = time.Millisecond
			_, err := c.MemoryUsage(context.Background(), Query{Namespace: "n", PodRegex: "p", Container: "c", Window: time.Hour})
			if err == nil {
				t.Fatal("expected an error")
			}
			if calls != tc.calls {
				t.Errorf("made %d calls, want %d (%v)", calls, tc.calls, err)
			}
		})
	}
}

func TestRetryRecovers(t *testing.T) {
	calls := 0
	c, srv, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if calls++; calls == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(matrixResponse([]string{"100"}, 1700000000, 60)))
	})
	defer srv.Close()
	c.retryBackoff = time.Millisecond
	s, err := c.MemoryUsage(context.Background(), Query{Namespace: "n", PodRegex: "p", Container: "c", Window: time.Hour})
	if err != nil || s.Len() != 1 {
		t.Fatalf("len=%d err=%v", s.Len(), err)
	}
}
