# Architecture

## Shape of the system

```mermaid
flowchart LR
  subgraph sources [Where usage comes from]
    prom[Prometheus]
    sim[Simulator]
    traces[Google and Alibaba traces]
  end
  k8s[Kubernetes API] -- "workloads, requests, OOM evidence" --> engine
  prom -- "model.Series" --> engine
  sim -- "model.Series" --> engine
  traces -- "model.Series" --> engine
  subgraph engine [Recommendation engine]
    strategy[Strategy: statistics only] --> gates[Gates: evidence and current request]
  end
  engine --> snap[(Snapshot)]
  snap --> api[REST API, metrics, koctl]
  snap -- "opted-in workloads" --> apply[Apply controller]
  apply -- "bounded patch" --> k8s
  engine --> study[Experiments and trace study]
```

One analysis cycle:

```mermaid
sequenceDiagram
  participant S as Service
  participant K as Kubernetes API
  participant P as Prometheus
  participant E as Engine
  S->>K: list pods and controllers per namespace
  loop each workload, 8 at a time
    S->>P: CPU, memory, throttling (range queries)
    P-->>S: up to 10,080 points each
    S->>E: series and evidence
    E-->>S: recommendation with reasons
  end
  alt every workload failed
    S->>S: keep the previous snapshot
  else
    S->>S: publish a new snapshot
    opt apply mode
      S->>K: dry run, then patch if unchanged since listing
    end
  end
```

## The decisions that shaped it

### A modular monolith, not microservices

The controller and API server run in one process. Splitting them would require a
shared store and a synchronisation protocol to solve a problem that does not
exist: the API serves a snapshot the controller produces, in memory, with a
read-write mutex.

The cost of this choice is that the API cannot scale independently of analysis.
That would begin to matter at a request rate far above what a dashboard and a
handful of engineers generate. Until then, the operational simplicity of one
binary, one deployment and one failure domain is worth more.

### `model.Series` is the only boundary that matters

Data acquisition and analysis meet at exactly one type. In production
`internal/promapi` produces it from a Prometheus range query; in research
`internal/simulator` produces it from a generative model. Nothing downstream can
tell the difference.

This is what allows the experimental findings to be read as statements about the
deployed system. If research mode ran a separate recommender, the experiments
would be measuring something that is not shipped.

### Strategies are pure; gates hold the evidence

```go
type Strategy interface {
    Target(s stats.Summary) float64   // statistics only
}

type Gate interface {
    Evaluate(in GateInput) GateResult // may see evidence and the current request
}
```

A `Strategy` may not consult the current request or reliability evidence. That
restriction keeps the experimental baselines honest: a "strategy" that could see
the current request could trivially never regress, and would no longer be a
baseline.

Gates then apply safety rules that *do* need that context — OOM history, data
sufficiency, how far the target is from what is deployed.

### The gate chain has one invariant

```
result.Target  >=  min(proposed, current)
```

A gate may hold the line, raise a target, or cancel a proposed change; it may
never produce a configuration more aggressive than both the strategy's proposal
and what is already running. The invariant is asserted at runtime and in tests.

The `min()` rather than the proposal alone is deliberate and was learned the hard
way: cancelling a marginal *increase* legitimately lowers the target back to the
current request. A stricter version of this assertion fired mid-experiment on a
9% proposed increase, which is the intended behaviour of the minimum-change gate.

Gate order is also not arbitrary:

1. **data sufficiency** — if the data cannot support a decision, nothing else applies
2. **OOM protection** — the hardest safety constraint, before any cosmetic rule
3. **usage exceeds request** — a workload already at its request is not over-provisioned
4. **instability** — erratic series make percentile estimates unreliable
5. **floor** — raise implausibly small targets
6. **minimum change** — last, so it sees the final target and can collapse a marginal change to NO_CHANGE

### Advisory by default, in three independent layers

1. `analysis.apply` defaults to false.
2. `rbac.allowApply` defaults to false, so the service account has no write verbs.
3. A workload is changed only if it carries the label
   `cost-optimizer.io/apply=enabled`.

Any one of these alone would prevent accidental mutation. All three are present
because the failure mode — restarting every pod in a production workload with a
request that is too small — is severe and silent until it is not.

### Snapshots, not request-time computation

The API serves the most recent completed analysis. Computing per request would
issue a burst of Prometheus queries on every dashboard refresh, turning a
monitoring dashboard into a load generator against the monitoring system it
depends on.

The cost is staleness bounded by `analysis.interval`, which is why
`optimizer_last_analysis_timestamp_seconds` exists and why the dashboard shows
staleness prominently: recommendations served after a long gap describe a cluster
that no longer exists.

## Package layout

| Package | Responsibility |
|---|---|
| `internal/model` | Domain types: `Series`, `Workload`, `Recommendation`. No dependencies on anything else in the project. |
| `internal/stats` | Percentiles, summaries, bootstrap intervals. Deliberately free of domain types. |
| `internal/recommender` | Strategies, gates, the engine, the policy. The core. |
| `internal/cost` | Allocation-based cost model, instance price catalog, node packing. |
| `internal/calibrate` | Safety margins from backtests (split conformal prediction). |
| `internal/apply` | Which recommendations may be written to the cluster, and how fast. |
| `internal/kube` | Discovery, owner resolution, OOM evidence, patching. |
| `internal/promapi` | Prometheus queries. The only place PromQL appears. |
| `internal/simulator` | Generative workloads, censoring, counterfactual replay. |
| `internal/trace` | Ingestion and normalisation of public production traces. |
| `internal/tracestudy` | Evaluation of the engine and baselines on those traces. |
| `internal/baseline` | The VPA target algorithm, for comparison. |
| `internal/experiment` | Matrix expansion, provenance, result records. Contains no right-sizing logic. |
| `internal/api` | Analysis service and HTTP handlers. |
| `internal/config` | Configuration loading and validation. |
| `internal/metrics` | The optimizer's own Prometheus instrumentation. |
| `pkg/quantity` | Kubernetes quantity conversion. The only place rounding happens. |
| `pkg/humanize` | Durations that round-trip through YAML readably. |

`internal/experiment` containing no right-sizing logic is a property worth
protecting: if it did, the experiments would be measuring code that is not
deployed.

## Scaling

[scalability.md](scalability.md) covers how far the design goes and what would
change beyond that; [performance.md](performance.md) has the measurements. In
short: Prometheus is the constraint, not the optimizer, and at measured query rates
10,000 workloads cost it about a minute per cycle.

## Failure modes

See [failure-modes.md](failure-modes.md) for the full table. The design
principle: **degrade to silence, never to a confident wrong answer.** When the
engine cannot support a decision it reports `INSUFFICIENT_DATA`; when evidence is
missing it withholds reductions; when Prometheus is unreachable it serves the
last snapshot and lets staleness metrics surface the problem, rather than
recomputing from nothing.
