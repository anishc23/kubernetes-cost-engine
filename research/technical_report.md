# Right-Sizing Kubernetes Workloads: A Ground-Truth Evaluation of Percentile Strategies and Their Reliability Cost

**A systems study with a reproducible benchmark and an open-source implementation.**

---

## Abstract

Kubernetes reserves capacity according to declared resource requests rather than
observed usage, and operators systematically over-declare because under-declaring
fails immediately and visibly while over-declaring fails slowly and invisibly.
Automated right-sizing promises to close that gap, but evaluating it is harder than
it appears: the usage data available to such a system is *censored by the very
configuration being evaluated* — throttled CPU is never recorded as used, and a
container killed at its memory limit never records the working set it was reaching
for. Comparing a recommendation against measured usage therefore cannot distinguish
a correct recommendation from one that suppressed the evidence against it.

We address this with generative ground truth and counterfactual replay. Synthetic
workloads are generated from known demand models; the recommendation engine sees
only a censored observation of a fitting window, and its output is replayed against
uncensored demand over a *held-out* horizon. We evaluate seven strategies across ten
workload classes, four safety margins and four observation windows, for 49,800
scored conditions, using the same engine that the production controller runs.

Four findings stand out. First, applying an explicit reliability constraint
**reverses** the ranking of strategies: mean and p50 lead on raw savings (69%) and
deliver zero median feasible savings, while p99 delivers the most. Second, no
percentile short of the maximum is universally safe — whether p95 is adequate is
determined by the workload's peak duty cycle, which the strategy cannot observe.
Third, the observed maximum is an estimate rather than a bound: sizing memory to it
without a margin survived only 47% of conditions. Fourth, a safety margin cannot
repair a statistic that structurally excludes the event it must cover — p95 memory
plateaus at 90% survival even at a 2.0x margin.

These results refuted the project's own shipped default. Its replacement was then
tested, under a protocol fixed in advance, on usage histories of 2,558 jobs from a
Google cluster and 4,146 applications from an Alibaba cluster. The constraint again
reversed the ranking, but two synthetic findings did not carry over, and the new
default, feasible on every synthetic workload, was too small for 5% and 13% of
production services. At an equal failure rate the observed maximum reserved less than
any percentile, for both resources on both traces. A default based on it, chosen on
half of the services, was too small for 2.0% and 4.1% of the other half. Replaying the
traces day by day, neither change detection nor margins adapted online improved on a slightly
larger margin.

Finally, a controlled experiment on a real, contended node separates capacity from
responsiveness: a service given 25% more CPU than its nominal demand answered 65% of requests
within 100 ms, and needed twice the demand to reach 99%.

We contribute the evaluation methodology, a reproducible benchmark, a study of which
synthetic findings transfer, and a tested Go implementation. We do not contribute a
novel algorithm.

---

## 1. Introduction

A Kubernetes pod declares how much CPU and memory it wants. The scheduler reserves
that much on a node. The pod then uses whatever it uses. The difference is capacity
that is paid for and idle, and across a cluster it is typically large: published
analyses of production traces consistently report requested CPU several times
actual usage.

Operators over-declare for a rational reason. The consequences are asymmetric:
under-declaring CPU causes throttling and latency, under-declaring memory kills the
process, and both are visible within minutes and attributed to the team that
declared them. Over-declaring costs money slowly, diffusely, and is charged to
somebody else. Locally rational behaviour aggregates into systematic waste.

Tools exist to correct this — the Vertical Pod Autoscaler, Goldilocks, several
commercial platforms — and they work by computing a high percentile of historical
usage. This paper does not propose a better one. It asks a prior question:

> **How would we know whether a right-sizing recommendation was good?**

That question turns out to be harder than the recommendation itself, for a reason
developed in §3, and answering it properly changes which strategies look best.

### Contributions

1. **A methodology** for evaluating right-sizing recommendations against ground
   truth, with observation censoring modelled explicitly and scoring on a held-out
   horizon (§3).
2. **A reproducible benchmark**: ten generative workload classes with known
   structure, seeded, provenance-stamped, with the evaluation harness decoupled from
   the recommender so another engine could be compared on identical terms (§5).
3. **An empirical study** of 49,800 conditions, reporting savings alongside the
   degradation and failures that produced them (§7).
4. **A transfer study**: which synthetic findings hold on 6,704 production services, under a
   protocol fixed in advance and with bounds where usage is censored (§9), followed by a
   drift study (§10) and a live latency experiment (§11).
5. **An implementation**: a tested Go engine, Kubernetes controller, Prometheus
   integration, REST API, Helm chart and CLI, sharing one recommendation code path
   with the experiments (§4).
6. **Negative and self-correcting results**, including the refutation of two of the
   project's own defaults and an ablation that initially measured nothing (§8).

---

## 2. Problem definition

A workload `w` declares requests `(c_w, m_w)` for CPU and memory. Over an
observation window it exhibits demand `D_w(t)` — the resources it *would* consume
if unconstrained. A right-sizing policy `π` maps observed usage to new requests:

```
π : observed usage over window  →  (c'_w, m'_w)
```

A recommendation is **good** if it reduces cost without causing the workload to
exceed its allocation in a way that matters. The two resources differ in what
"matters" means:

- **CPU is compressible.** Demand above the request is delayed: the container is
  throttled, latency rises, the process survives. Recoverable by raising the
  request.
- **Memory is incompressible.** Demand above the limit is fatal: the kernel kills
  the process. Not recoverable, and the restart itself costs availability.

This asymmetry is the central systems fact of the problem, and it motivates
treating the two resources with separate policies rather than one parameterised
formula.

---

## 3. The evaluation problem, and why it drives the design

### 3.1 Measurement is censored by the configuration under test

Suppose we evaluate a CPU recommendation by applying it and checking measured
usage. If the request was too low, the container was throttled — so measured usage
sits *at* the request, not above it. The evaluation reports full utilisation and no
violation, for a configuration that degraded the service.

Memory is worse. A container killed at its limit never records the working set it
was reaching for; its series tops out exactly at the limit that killed it. The
observation is censored precisely at the value we need to estimate.

> **Measured usage is censored by the configuration under test, and the censoring
> is most severe exactly where the configuration is wrong.**

A corollary with practical bite: an iterative right-sizing loop that reduces a
request, observes usage under the reduced request, and reduces again is
reading its own interference as evidence of over-provisioning. §8 shows this
empirically — on a censored series, a maximum-based policy recommends the very
limit that is killing the workload (16% survival against 47% on healthy series).

### 3.2 Generative ground truth

The study separates demand from observation:

```
  generative model
        │
        ▼
   demand trace ──────────────────────────────────┐
        │                                         │
        │ censor by deployed configuration        │ (never shown to the engine)
        ▼                                         │
  observed series                                 │
        │                                         │
        ▼                                         │
  recommendation engine  ── production code ──    │
        │                                         │
        ▼                                         │
   recommendation ─────────► replay against demand ◄┘
                                    │
                                    ▼
                       throttling, OOMKills, cost
```

The engine sees the observation; it is scored against the demand, over a period it
never saw.

### 3.3 Train/test separation

Each trace splits into a fitting window and a held-out evaluation horizon. Scoring
on the fitting window would measure how well a percentile describes the data it was
computed from — arithmetic, not a result. The horizon is anchored at the end of the
trace so every window length is scored against the same future, making the window
comparison about history rather than about different futures.

### 3.4 Replay semantics

Both choices are pessimistic, and both are methodological rather than merely
cautious:

- **CPU request as ceiling**, modelling a contended node. The alternative makes CPU
  under-provisioning consequence-free in the model, which makes the CPU comparison
  uninformative. Reported CPU violation rates are an upper bound.
- **Memory limit = request** (Guaranteed QoS). Without a limit, kills depend on
  co-tenancy the model does not represent. Exact for Guaranteed pods, an upper bound
  for Burstable ones.
- **OOMKills counted per episode**, with a cooldown, so the metric counts kill–restart
  episodes rather than measuring excursion length.

---

## 4. System design

```
                        Kubernetes API (client-go)
                                  │
                                  ▼
                        Workload discovery
                   (controller ownership, requests,
                    restart and OOM evidence)
                                  │
   Prometheus ────────────────────┤
   (usage history)                │
                                  ▼
                        ┌───────────────────┐
                        │   model.Series    │ ◄── internal/simulator
                        └─────────┬─────────┘     (research mode)
                                  ▼
                        Recommendation engine
                      ┌───────────┴───────────┐
                      │  Strategy (pure stat) │
                      │  Gate chain (safety)  │
                      └───────────┬───────────┘
                    ┌─────────────┴─────────────┐
                    ▼                           ▼
              Cost estimate               Risk classification
                    └─────────────┬─────────────┘
                                  ▼
                     REST API · CLI · Prometheus metrics
```

**One engine, two modes.** The experiments invoke the same `recommender.Engine`
that the controller does, through the same entry point. Only the data source
differs, and both produce `model.Series`. This is what licenses reading the
findings as statements about the deployed system rather than about a research
prototype.

**Strategies are pure.** A `Strategy` maps a statistical summary to a target and
may not consult the current request or reliability evidence. That restriction keeps
the baselines honest: a "strategy" that peeked at the current request could
trivially never regress.

**Gates are separate, ordered, and monotone.** Safety rules — data sufficiency, OOM
protection, usage-exceeds-request, instability, floors, minimum change — are applied
after the strategy and may only hold the line or raise a target. The invariant is
`result ≥ min(proposed, current)`, asserted at runtime and in tests. It caught a
genuine design error during an experiment run: the minimum-change gate legitimately
lowers a target when cancelling a marginal *increase*, which the original,
stricter invariant had not anticipated.

**Advisory by default.** Recommendations are read-only unless `--apply` is set
explicitly; only requests are patched, never limits; and `BLOCKED` or
`INSUFFICIENT_DATA` decisions are never applied — those are exactly the cases where
the engine declined to make a claim.

---

## 5. Experimental methodology

Ten workload classes with known generative structure (§Experimental Setup). The
three CPU burst classes are calibrated to span three distinct regimes — both
percentiles see the peak, only p99 sees it, neither sees it — so that a failure can
be attributed to peak *duration* rather than peak *height*. Class properties are
asserted by tests, so a change that collapsed the regimes fails the build rather
than silently invalidating the workload-class findings.

**Metrics.** Cost (savings fraction), efficiency (utilisation), risk (violation
rate *and* throttle fraction; OOMKills and survival), accuracy against ground truth
(signed relative error, measured against p99 for CPU and against the maximum for
memory — the operating target each resource actually has), and stability (median
`|log2(r_t/r_{t-1})|` across scheduled recomputations).

**The constrained objective.** `feasible ⟺ zero OOMKills ∧ unserved CPU work ≤ 1%`.
A constraint rather than a weighted score, because a weighted score requires
choosing how many OOMKills a dollar is worth, and encoding such an exchange rate
lets a policy trade reliability at a rate no operator agreed to.

**Statistics.** Medians with 95% percentile-bootstrap intervals over 10 realisations;
Wilson intervals for proportions. No significance tests, deliberately: with
thousands of conditions any p-value is underpowered per comparison and hopelessly
multiple-compared across them, and because seeds are draws from an author-chosen
generative model, significance would describe the simulator rather than workloads.

---

## 6. Implementation

A Go service of about 11,000 lines with 7,600 lines of tests; [architecture.md](../docs/architecture.md)
describes it.
Deployment via Helm with least-privilege RBAC, non-root containers, a read-only
root filesystem and dropped capabilities. Observability through Prometheus metrics
on the optimizer itself, including which safety gates fired — a spike in
OOM-protection firings means workloads started failing, while a spike in
data-sufficiency firings usually means the metrics pipeline broke.

Analysis in Python (pandas, numpy, matplotlib): the production system is Go,
the scientific analysis is Python, and neither is asked to be the other.

---

## 7. Results

Full treatment with figures in [results.md](results.md). The headline findings:

| Finding | Evidence |
|---|---|
| The reliability constraint **reverses** the strategy ranking | mean/p50: 69% raw savings → **0%** feasible; p99: 57% → 18.9% |
| No percentile short of max is universally safe | bursty-cpu: p95 leaves 34% of demanded work unserved, p99 leaves 0%; spiky-cpu: **p99 leaves 8.5%**, only max succeeds |
| The observed maximum is an estimate, not a bound | memory max x1.0 survived **47%** of conditions |
| A margin cannot repair an excluding statistic | memory p95 plateaus at **90%** survival even at a 2.0x margin; max reaches 100% at 1.2x |
| CPU and memory fail on **different workloads** | CPU fails on bursty/spiky-cpu; memory fails on bursty/growing/sawtooth-memory and mixed |
| Universal safety is expensive | best universally-feasible: **31.4%** savings; best at any risk: 77.9% |
| A short window is worse on every axis | 1h vs 72h: more aggressive, 53% vs 67% feasible, 0.070 vs 0.000 volatility |

---

## 8. Ablation and self-correction

**Resource-specific policies (Ablation C)** raise the best universally-safe saving
from 30.2% to 31.4% — real, modest, and smaller than the design argument implies.
The larger effect is per-class, where the best policy varies from `mean x1.15` to
`max x1.0` across classes.

**OOM protection (Ablation A)** initially returned bit-identical results with the
gate on and off. The cause was a flaw in the experiment, not the gate: every
catalog workload is over-provisioned, so none had OOM history for the gate to act
on. **An ablation that cannot observe the component it ablates measures nothing**,
and reporting "no effect" from it would have been a false negative produced by the
design. The corrected experiment deploys workloads at 35% of their memory request,
creating the already-failing, censored population the gate exists to protect. There
it fires on 10.6% of conditions and cuts kill episodes by 12% at no cost in
savings — narrow, free, and rescuing nothing, since an under-provisioned workload
needs an increase.

**All gates removed (Ablations B, D, E)** changes pooled savings by 0.6 points and
feasibility by 1.8. But on the idle class the floor gate is the difference between
recommending 10–20m and 4.9–13.9m, the latter below the granularity at which CFS
enforces quota. Aggregate ablation metrics hide effects concentrated in a minority
of workloads.

**The project's own default was refuted.** It shipped with CPU p95 x1.15 on the
reasoning that CPU degradation is recoverable. The reasoning is sound; the default
left 34% of demanded work unserved on bursty workloads. The replacement was derived
from the data — p99 at 1.25x is safe everywhere except the spiky class, and observed
burstiness separates that class cleanly (38–43 against a maximum of 13.0 elsewhere)
— and confirmed in a dedicated run: 100% feasibility on every class and seed at
33.7% median savings, against p95's 58% savings at 80% feasibility. The burstiness
threshold was flagged as the project's most overfitted parameter. Section 9 shows that
it was.

---

## 9. External validation

Full treatment in [external_validation.md](external_validation.md); the
[protocol](external_validation_protocol.md) was committed before the study was run.

The same engine was run on four days of history per service and judged on the next two.
Where usage was capped by a limit, demand is unknown, and failure rates are reported as
intervals.

| | Google 2011 | Alibaba 2018 |
|---|---|---|
| Services | 2,558 | 4,146 |
| Previous CPU default: fails | 5.2% | 13.1% |
| Revised CPU default, held-out half: fails | **2.0%** | **4.1%** |
| Memory default: fails | 2.1% | 0.6% to 38.5% |
| VPA, CPU: fails | 15.0% | 32.3% |

**What transferred:** the reversal of the ranking on CPU; that the maximum is not a
bound; that longer history is more reliable.

**What did not:** burstiness as a marker of risk (the gate prevented 18% and 3% of
failures, because many services moved to a level not seen before); CPU and memory
failing on different workloads (in production they coincide 2.0 to 2.5 times more often
than chance).

**What was new:** compared at equal reliability rather than equal margin, percentiles
are the expensive choice. A margin on a percentile must cover the most uneven service
and is paid by all of them; the maximum already carries each service's own peak.

---

## 10. Following workloads through time

Details in [drift.md](drift.md). About 40% of the CPU failures in §9 needed more than anything
in the fitted history, so the traces were replayed day by day with six policies. Recomputing
the plain policy daily removed 12% to 21% of failures in three of four cases. A change-point
rule and adaptive conformal margins did no better than choosing a slightly larger margin.
Failures of a maximum-based policy are by construction demand not seen before, and usage
history does not announce the day it arrives. The engine was left as it was.

---

## 11. What a user would notice

Details in [live.md](live.md). The criterion used so far counts CPU work as served even if it
is served late. On a two-CPU Kubernetes node shared with a neighbour that wanted all of it, an
HTTP service with a known demand was given requests from half to twice that demand:

| Request / nominal demand | Idle node: within 100 ms | Contended |
|---:|---:|---:|
| 1.1 | 100% | 4% |
| 1.25 | 100% | 65% |
| 2.0 | 100% | 99% |

Without contention the request had no effect. With it, queues formed long before capacity ran
out. The CPU failure rates in §9 are therefore too optimistic for latency-sensitive services on
busy nodes and too pessimistic on idle ones. The memory assumption held: containers were
killed when, and essentially only when, their limit was below their working set.

---

## 12. Threats to validity

Treated in full in [threats_to_validity.md](threats_to_validity.md). The principal
threats:

- **The traces are old and few.** 2011 and 2018, two companies, long-lived services
  only, neither a Kubernetes cluster.
- **Usage is not demand.** On the trace where it is capped, 38% of the memory
  outcomes cannot be resolved.
- **Synthetic workloads are not production workloads.** Section 9 measures how much
  that mattered: two of the synthetic findings did not transfer.
- **Capacity is not responsiveness.** Section 11 shows the gap on one synthetic service and
  one machine. How large it is elsewhere is unknown.
- **The new default was chosen on part of the traces it was tested on,** though on different
  services. A third trace would be a stronger test.
- **30-second resolution** means sub-scrape excursions are unrepresentable — the
  regime where percentile policies are most dangerous.
- **"Savings" measures allocation, not spend.** Comparative claims are robust to the
  pricing assumption because it cancels; absolute ones are not.

---

## 13. Related work

Autopilot (Rzadca et al., EuroSys 2020) is the closest published system: vertical
scaling at Google, evaluated in deployment. Percentile targets with separate CPU and
memory handling are the Vertical Pod Autoscaler's design. Conformal prediction has
been applied to VM right-sizing in a 2026 preprint. The contribution here is an
evaluation: one that models censoring, separates the statistic from the margin, and
reports which synthetic findings survive on production workloads. References and
details are in [related_work.md](related_work.md).

---

## 14. Conclusion

The question this study set out to answer was not how to right-size Kubernetes
workloads, but how to tell whether a right-sizing recommendation was any good. That
question is harder than it looks, because the data available to answer it is
censored by the decision being evaluated.

Taking the censoring seriously changes the answers. Under a reliability constraint
the ranking of strategies reverses. No percentile short of the maximum is
universally safe, and which one suffices is determined by a workload property the
strategy cannot see. The observed maximum is not a bound, and a safety margin
cannot rescue a statistic that excludes the event it must cover.

On production workloads one lesson stands out: compared at equal reliability, the choice of
statistic matters more than the margin, and the observed maximum is the cheapest choice.
Percentiles look economical because they are usually allowed to fail more often.

These experiments refuted the project's own default policy twice, once in simulation and once
on production traces, and an ablation was found to be measuring nothing at all. All are
reported. A study whose experiments can only confirm its design is not measuring the design.

---

## 15. Future work

Ordered by expected value: a CPU criterion based on latency instead of unserved work; a recent
Kubernetes trace with OOM events linked to containers; reacting within minutes through in-place
resizing, since history does not predict level shifts; a third trace for the revised default;
joint request and limit optimisation.

Deliberately excluded: a deep-learning recommender. Nothing in these results
suggests the bottleneck is model capacity. The failures observed come from
statistics that structurally exclude the events they must cover, and from
measurement censored by the configuration under test. Neither is fixed by a more
expressive function approximator, and both are made harder to diagnose by one.

---

## Reproducing this report

```bash
make test          # unit, integration and property tests
make reproduce     # re-run all experiments, recompute all tables, compare
make analysis traces-analysis   # regenerate the figures
make kind-e2e      # end-to-end validation on a real cluster
```

Every figure and table is generated from the files in `experiments/results/`. The headline
numbers in the text are checked against them by `make reproduce`, also in CI.

## Document map

| Document | Contents |
|---|---|
| [research_questions.md](research_questions.md) | RQs and falsifiable predictions |
| [methodology.md](methodology.md) | Censoring, replay, metrics, statistics |
| [experiments.md](experiments.md) | Workload catalog, configs, reproduction |
| [results.md](results.md) | Full results with figures |
| [discussion.md](discussion.md) | Interpretation and implications |
| [limitations.md](limitations.md) | What the system does not do |
| [threats_to_validity.md](threats_to_validity.md) | What could make the findings wrong |
| [external_validation.md](external_validation.md) | The study on Google and Alibaba traces |
| [drift.md](drift.md), [live.md](live.md) | The drift study and the live experiment |
| [datasets.md](datasets.md) | Trace selection and limitations |
| [reproducibility.md](reproducibility.md) | How to regenerate everything |
| [related_work.md](related_work.md) | What exists and what is different |
