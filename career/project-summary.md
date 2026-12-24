# Project Summary

**Kubernetes Cost Optimization Engine** — a resource right-sizing system for
Kubernetes and a ground-truth evaluation of whether right-sizing recommendations
can be trusted.

*Everything below is backed by code in this repository or by measurements in
`experiments/results/`. No claim here is aspirational.*

---

## One paragraph

Kubernetes reserves capacity by declared request rather than usage, so clusters
carry substantial idle reservation. Tools correct this by recommending a statistic of
past usage. This project asks how one would know whether such a recommendation was
*good*, which is hard because usage is censored by the configuration being judged. It
evaluates recommendations against generated demand (49,800 synthetic conditions) and
against production traces (6,704 services from Google and Alibaba clusters), using the
same Go engine it deploys. Its main result: at equal reliability, sizing from the
observed maximum is cheaper than from any percentile.

---

## What was built

**Production system** (Go 1.27)

- Recommendation engine with pure statistical strategies and a chain of safety
  gates, separated so that experimental baselines cannot cheat
- Kubernetes discovery via client-go, including Pod → ReplicaSet → Deployment
  ownership resolution and OOMKill evidence extraction
- Prometheus integration with deliberately chosen queries (`rate()` not `irate()`,
  working set not `usage_bytes`) and documented trade-offs
- Allocation-based cost model with per-unit rates derived from instance pricing
- Versioned REST API, CLI, Prometheus instrumentation, Grafana dashboard
- Helm chart with least-privilege RBAC and render-time guardrails against
  dangerous configurations

**Research framework**

- Generative workload simulator: ten classes with known demand, calibrated to span
  distinct failure regimes
- Counterfactual replay: recommendations scored against uncensored demand over a
  held-out horizon
- Experiment runner with matrix expansion, seeded determinism and full provenance
- Python analysis producing every figure and table in the report
- Ingestion of the Google 2011 and Alibaba 2018 cluster traces (1.4 billion rows), with
  a protocol of hypotheses committed before the study was run
- A reimplementation of VPA's algorithm, checked against the upstream module
- Safety margins calibrated by split conformal prediction

**Testing**

Unit tests cross-checked against numpy; property tests for invariants; fake
Kubernetes clientset tests; Helm chart render tests asserting RBAC properties;
end-to-end validation on a kind cluster with real load generators.

---

## What was discovered

**On production traces** ([report](../research/external_validation.md)):

- At a 5% failure rate the observed maximum reserved less than any percentile, for both
  resources on both traces.
- The previous CPU default, 100% feasible in simulation, was too small for 5% and 13% of
  services. Its replacement, chosen on half of them, was too small for 2.0% and 4.1% of
  the other half.
- Findings 1 (for CPU) and 3 below held. Finding 5 did not.

**In simulation,** six findings, each measured against ground truth the engine never saw:

1. **A reliability constraint reverses the ranking of strategies.** Mean and p50
   lead on raw savings (69%) and deliver zero savings that survive the constraint.
   Evaluating savings without measuring what they cost does not merely overstate
   the benefit — it inverts the ordering.

2. **No percentile short of the maximum is universally safe.** p95 leaves 34% of
   demanded CPU work unserved on bursty workloads; on spiky workloads even p99
   leaves 8.5%. The safe percentile is determined by the workload's peak duty
   cycle, which the strategy cannot observe.

3. **The observed maximum is not an upper bound.** Sizing memory to it without a
   margin survived only 47% of conditions — the maximum of a finite sample
   estimates a distribution's tail rather than bounding it.

4. **A safety margin cannot repair a statistic that excludes the event.** Memory
   p95 plateaus at 90% survival even at a 2.0× margin, because on the bursty-memory
   class p95 is ~27% of the peak.

5. **CPU and memory fail on different workloads**, not merely to different degrees
   — which is why a unified policy must be conservative enough for the union of
   both failure sets.

6. **A short observation window is worse on every axis at once** — more aggressive,
   less reliable, and an order of magnitude more volatile. Not a trade-off.

---

## Evidence of research discipline

- **The project's own default was refuted twice,** the second time on production traces
  after being 100% feasible in simulation. It first shipped with
  CPU p95 × 1.15; that default left 34% of demanded work unserved on bursty
  workloads. It was replaced with an evidence-derived policy and validated in a
  confirmatory run.
- **An ablation that measured nothing is reported as such.** The OOM-protection
  ablation initially returned bit-identical results because every catalog workload
  was over-provisioned and so never OOMed — the gate had nothing to act on. The
  design flaw is diagnosed in the results rather than quietly fixed.
- **The most overfitted parameter was named as such, then tested.** The burstiness
  threshold prevented 18% and 3% of the failures it was meant to, and was removed.
- **No significance tests**, with the reasoning given: the seeds are draws from an
  author-chosen generative model, so significance would describe the simulator
  rather than workloads.
- **Related work review concludes the algorithms are not novel**, and repositions
  the contribution as methodology and study.

---

## Technical skills demonstrated

**Languages and tools** — Go (concurrency, interfaces, testing, benchmarks),
Python (pandas, numpy, scipy, matplotlib), Kubernetes (client-go, controllers,
RBAC, QoS, CFS semantics), Prometheus (PromQL, range queries, instrumentation),
Helm, Docker (multi-stage, distroless, multi-arch), kind, Make, Git.

**Engineering** — API design and versioning, structured logging, graceful
shutdown, health/readiness semantics, configuration validation, least-privilege
security, failure-mode analysis, scalability design.

**Research** — experimental design, controlled workload construction, train/test
separation, ground-truth evaluation, bootstrap and Wilson intervals, ablation and
sensitivity analysis, threats-to-validity analysis, technical writing.

---

## Honest limitations

- The traces are from 2011 and 2018 and cover long-lived services only. Nothing was
  measured on a live production cluster.
- Where usage was capped, demand is unknown: 38% of Alibaba's memory outcomes cannot be
  resolved.
- The replay model treats the CPU request as a ceiling and memory limit as equal to
  request; both make reported risk an upper bound.
- Savings are allocation-based estimates, not spend.
- Benchmarked at 1,000 workloads; larger figures are extrapolated.

---

## Reproducing everything

```bash
make test          # unit, property, fake-cluster and chart tests
make experiments   # 49,800 conditions, ~2 minutes
make analysis      # every figure and table
make traces-analysis  # the production-trace study, from committed results
make kind-e2e      # end-to-end on a real cluster
```
