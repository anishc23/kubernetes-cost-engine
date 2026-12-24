# Kubernetes Cost Optimization Engine

[![CI](https://github.com/anishc23/kubernetes-cost-engine/actions/workflows/ci.yml/badge.svg)](https://github.com/anishc23/kubernetes-cost-engine/actions/workflows/ci.yml)
[![License: Apache 2.0](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![Release](https://img.shields.io/github/v/release/anishc23/kubernetes-cost-engine)](https://github.com/anishc23/kubernetes-cost-engine/releases)
[![Go](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)](go.mod)

**Sizes Kubernetes CPU and memory requests from usage history, and tests whether such
advice can be trusted**, on synthetic workloads with known demand and on production
traces from Google and Alibaba.

[**Interactive explorer**](https://anishc23.github.io/kubernetes-cost-engine/) ·
[External validation](research/external_validation.md) ·
[Technical report](research/technical_report.md) ·
[Architecture](docs/architecture.md)

---

## The question

Kubernetes reserves capacity by *declared request*, so clusters carry a lot of idle
reservation. Tools fix that by recommending a statistic of past usage plus a safety
margin. This project asks what happens next: **how often would the workload have
needed more?**

Usage data alone cannot answer that. CPU a container was denied is never recorded as
used, and a container killed at its memory limit never records what it was reaching
for. The data is censored by the very configuration being judged, most of all when that
configuration is too tight. So the engine is evaluated twice:

| | Demand | Scale |
|---|---|---|
| **Simulation** | generated, so known exactly | 49,800 conditions, 10 workload classes |
| **Production traces** | known only up to the cap; failure rates reported as intervals | 6,704 services, 1.4 billion usage rows |

Both run the same recommendation engine that is deployed.

## What was found

**The statistic matters more than the safety margin.** Give every statistic whatever
margin it needs to fail for 5% of services, and the observed maximum reserves the
least, for both resources on both traces. Percentiles look economical only while they
are allowed to fail more often.

![What each statistic saves at the same failure rate](analysis/figures/fig15_equal_reliability.png)

*Margins (in brackets) were calibrated on half of the services and judged on the other
half.*

**The project refuted its own default. Twice.**

| CPU default | Basis | Too small for (Google / Alibaba) |
|---|---|---|
| p95 × 1.15 | intuition | refuted in simulation: 34% of demanded work unserved on bursty workloads |
| p99 × 1.25 + burstiness gate | simulation, 100% feasible there | 4.4% / 12.8% of held-out services |
| **max × 1.10** | half of the services in both traces | **2.0% / 4.1%** of the other half |

The new default gives up one to five points of savings and still saves 46% and 80% of
reserved CPU on those services.

**What simulation got right, and wrong**, against [hypotheses and rejection rules
committed beforehand](research/external_validation_protocol.md):

| Finding from simulation | On production traces |
|---|---|
| A reliability constraint reverses the ranking of strategies | Held for CPU |
| The observed maximum is not an upper bound | Held: 24% of Google's services outgrew it within two days |
| Longer history is more reliable | Held |
| High burstiness marks risky workloads | **Refuted**: most failures were services moving to a new level |
| CPU and memory fail on different workloads | **Refuted**: they coincide 2 to 2.5 times more often than chance |

**What did not help.** Detecting level shifts and adapting margins online, tested [day by
day](research/drift.md), did no better than a slightly larger margin. The failures left
over happen on the day a service changes, before its history shows anything.

**What users would feel.** All of this counts capacity, not response times. In a [live
experiment](research/live.md) on a fully busy node, a service with 25% more CPU than its
nominal demand answered only 65% of requests within 100 ms; it took twice the demand to
reach 99%. On an idle node, half the demand was enough. The CPU default suits work that can
wait. Latency-sensitive services on busy nodes need a larger factor.

![Latency against the CPU request](analysis/figures/fig17_live.png)

**And one thing that cannot be known.** 38% of Alibaba's applications touched their
memory limit. What they needed is not in the data, so their memory failure rate is
reported as "0.6% to 38.5%".

Details, intervals and limits: [external_validation.md](research/external_validation.md).

---

## What it looks like

Real output, from a real cluster (kind + Prometheus + synthetic load generators):

```
$ koctl recommend --namespace demo

NAMESPACE  WORKLOAD        CONTAINER  CPU NOW  CPU REC  CPU   MEM NOW  MEM REC  MEM   RISK  $/MO SAVED
demo       bursty-cpu      app        600m     230m     down  384Mi    158Mi    down  LOW   9.66
demo       idle            app        100m     20m      down  192Mi    40Mi     down  LOW   4.70
demo       growing-memory  app        250m     70m      down  512Mi    512Mi    keep  LOW   4.42
demo       stable-cpu      app        200m     60m      down  384Mi    130Mi    down  LOW   4.09

Allocation-based estimate over 4 workloads (policy a1890b8c77be)
  current:     $34.93/month
  recommended: $12.07/month
  savings:     $22.86/month (65.4%)
  whole nodes: 1 -> 1 m5.xlarge if these pods were repacked, saving $0.00/month
  decisions:   7 decrease, 0 increase, 1 no change, 0 blocked, 0 insufficient data

This prices reserved capacity, not cloud invoices. A saving is realised only when
the freed capacity lets the cluster run fewer nodes. See docs/cost-model.md.
```

The requests fell by two thirds and the bill would not have moved: it is one node before
and one node after. The tool says so.

Every recommendation carries its evidence:

```json
{
  "decision": "BLOCKED",
  "risk": "HIGH",
  "current": "2Gi",
  "reason": "memory reduction withheld: 2 OOMKill(s) observed, so the working-set
             series is censored and understates true demand",
  "gates": ["oom-protection"],
  "observed": { "mean": "680.4Mi", "p95": "720.1Mi", "max": "780.0Mi", "burstiness": 1.15 },
  "strategy": "max", "safety_factor": 1.25, "samples": 10080
}
```

`BLOCKED` still reports the target the statistics produced, so the gate's effect is
measurable rather than invisible.

### The dashboard

![Grafana dashboard showing cost, recommendation decisions and optimizer health](docs/images/grafana-dashboard.png)

A live capture from the local `kind` stack (`make kind-up`), not a mock-up. Three
things on it are worth pointing out, because they are what the engine is trying to
tell an operator:

- **`INSUFFICIENT_DATA` is 42% of CPU decisions here**, and that is the dashboard
  working. The cluster had been running about half an hour against a 30-minute
  window, so for many containers the engine correctly declined to make a claim
  rather than producing a confident number from a handful of samples.
- **Safety gates fired** shows *which* rule withheld a recommendation. A rise in
  `oom-protection` means workloads started being killed; a rise in
  `data-sufficiency`, as here, usually means the metrics pipeline is thin or new —
  a distinction that is invisible if you only plot savings.
- **Time since last successful analysis** is given its own panel because a stale
  recommendation describes a cluster that no longer exists. It is the first thing
  to alert on.

The dashboard JSON lives in [`dashboards/`](dashboards/) and the Helm chart can
provision it into an existing Grafana with `grafanaDashboard.enabled=true`.

---

## Quick start

### Look at the research

Open the [explorer](https://anishc23.github.io/kubernetes-cost-engine/), or regenerate
everything:

```bash
make experiments analysis   # synthetic study: 49,800 conditions, about a minute
make traces-analysis        # trace tables and figures from the committed results
make traces-fetch traces    # the trace study from the raw data (27 GB download)
```

### Run it against a real cluster

```bash
make kind-e2e      # kind + Prometheus + demo workloads + optimizer + tests
```

Or against your own:

```bash
helm install cost-optimizer oci://ghcr.io/anishc23/charts/k8s-cost-optimizer \
  --namespace cost-optimizer --create-namespace \
  --set prometheus.address=http://prometheus.monitoring.svc.cluster.local:9090

kubectl -n cost-optimizer port-forward svc/cost-optimizer-k8s-cost-optimizer 8080:8080
curl -s localhost:8080/api/v1/summary | jq
```

**This does not modify your cluster.** Mutation requires two independent settings
and is off by default — see [docs/security.md](docs/security.md).

---

## Safety model

The most realistic harm this tool can do is not a security breach. It is applying
a memory reduction to a production workload that then gets OOMKilled under load.
The controls are weighted accordingly:

- **Recommendation-only by default.** Mutation needs `analysis.apply=true`,
  `rbac.allowApply=true` *and* a label on each workload. Setting only the first fails
  at Helm render time.
- **Bounded when enabled.** At most half off a request per step, five workloads per
  cycle, one change per workload per day, each dry-run first and rejected if the
  workload was edited in the meantime.
- **Requests only, never limits.** A memory limit determines when the kernel kills
  the process; no usage series justifies changing that automatically.
- **`BLOCKED` and `INSUFFICIENT_DATA` are never applied** — those are exactly the
  cases where the engine declined to make a claim.
- **OOM history blocks memory reductions.** An OOMKilled container's series is
  censored and understates demand.
- **Missing evidence blocks memory reductions.** Absent evidence is not evidence of
  absence.
- **No `delete` verb, no secret access**, ever — enforced by chart tests.

Design principle throughout: **degrade to silence, never to a confident wrong
answer.**

---

## Repository map

| Path | Contents |
|---|---|
| [`research/`](research/) | The study: questions, methodology, results, threats to validity |
| [`docs/`](docs/) | Architecture, algorithm, cost model, security, failure modes, troubleshooting |
| [`internal/recommender/`](internal/recommender/) | Strategies, safety gates, the engine |
| [`internal/simulator/`](internal/simulator/) | Generative workloads, censoring, counterfactual replay |
| [`internal/trace/`](internal/trace/), [`internal/tracestudy/`](internal/tracestudy/) | Production trace ingestion and evaluation |
| [`internal/calibrate/`](internal/calibrate/) | Margins from backtests (split conformal prediction) |
| [`internal/apply/`](internal/apply/) | Bounded, opt-in writes to the cluster |
| [`internal/baseline/`](internal/baseline/) | VPA's algorithm, checked against upstream |
| [`internal/experiment/`](internal/experiment/) | Matrix expansion, provenance, results — **no right-sizing logic** |
| [`experiments/configs/`](experiments/configs/) | Version-controlled experiment specifications |
| [`analysis/`](analysis/) | Python analysis; every figure and table |
| [`helm/`](helm/) | Chart with least-privilege RBAC and render-time guardrails |

Start with [`research/technical_report.md`](research/technical_report.md) for the
study, or [`docs/architecture.md`](docs/architecture.md) for the system.

---

## Documentation

**Research** — [Problem statement](research/problem_statement.md) ·
[External validation](research/external_validation.md) and its
[protocol](research/external_validation_protocol.md) ·
[Drift study](research/drift.md) ·
[Live experiment](research/live.md) ·
[Datasets](research/datasets.md) ·
[Technical report](research/technical_report.md) ·
[Methodology](research/methodology.md) ·
[Experiments](research/experiments.md) ·
[Results](research/results.md) ·
[Threats to validity](research/threats_to_validity.md) ·
[Limitations](research/limitations.md) ·
[Related work](research/related_work.md) ·
[Reproducibility](research/reproducibility.md)

**Engineering** — [Architecture](docs/architecture.md) ·
[Design decisions](docs/design-decisions.md) ·
[Recommendation algorithm](docs/recommendation-algorithm.md) ·
[API reference](docs/api.md) ·
[Performance](docs/performance.md) ·
[Scalability](docs/scalability.md) ·
[Security](docs/security.md) ·
[Cost model](docs/cost-model.md) ·
[Failure modes](docs/failure-modes.md) ·
[Troubleshooting](docs/troubleshooting.md) ·
[Audit](docs/audit.md) ·
[Phase reports](docs/phase-reports.md)

---

## What this is not

Stated plainly, because a tool that overstates itself is worse than one that
reports a narrower but honest result:

- **Not a novel algorithm.** Percentile targets with separate CPU and memory handling
  are the Vertical Pod Autoscaler's design, and conformal prediction has been applied to
  VM right-sizing before. See [related work](research/related_work.md).
- **Not better than VPA.** VPA's default saves more and fails more; it aims at a
  different point and corrects itself continuously, which this evaluation does not
  credit.
- **Not validated in production.** The traces are real but historical (2011 and 2018).
  Nothing here was measured on a live production cluster. The latency
  experiment ran on one laptop with one synthetic service.
- **Not a cloud bill.** Savings are reserved capacity, with a separate estimate of how
  many whole nodes that would free.

The claim is about an evaluation: how to judge such recommendations, and what happens
when you do.

---

## Status and license

Research project with a deployable implementation: unit, property, fuzz, fake-cluster,
chart and end-to-end tests, the last on a real kind cluster including apply mode.
Releases are scanned, signed and carry an SBOM. Not validated in production.

Licensed under the [Apache License 2.0](LICENSE). Contributions welcome — see
[CONTRIBUTING.md](CONTRIBUTING.md); the most valuable kind is evidence that
contradicts the findings.
