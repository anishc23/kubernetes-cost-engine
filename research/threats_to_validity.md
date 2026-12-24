# Threats to Validity

This document states what could make the findings in [results.md](results.md)
wrong, ordered by how likely each is to matter. It is written to be useful to
someone deciding how much weight to put on the results, which means being specific
about failure modes rather than offering general disclaimers.

---

## External validity — the largest threat

### Synthetic workloads are not production workloads

**The threat.** Every reported result comes from ten generative workload classes
designed by the author. Real services are driven by user traffic, deployment
events, retries, cache warming, garbage collection, neighbour interference and
failure cascades. None of that is represented.

**Why the study is built this way.** Ground truth is unobtainable on a real
cluster: measured usage is censored by the configuration under test (see
[methodology.md](methodology.md)). The choice was between exact ground truth on
synthetic demand and no ground truth on real demand. This study takes the first
and states the cost.

**Specific ways this could invalidate the findings.**

- Real demand is autocorrelated over long horizons — diurnal, weekly, release
  cycles — in ways the generator represents only crudely. The observation-window
  findings (RQ6) are the most exposed: a real 24-hour window may capture far more
  or far less structure than a synthetic one.
- Real bursts are correlated *across* workloads (a traffic spike hits everything).
  This study evaluates workloads independently, so it cannot see cluster-level
  effects, and correlated bursts would make the reported per-workload risk an
  underestimate of cluster-level risk.
- The classes were designed to be structurally distinct so that the strategy
  comparison would be informative. That is good experimental design and it is also
  a selection effect: real workloads may cluster in a region of the space where the
  strategies differ less.

**How it turned out.** The questions were repeated on traces from Google and Alibaba
([external_validation.md](external_validation.md)). The central finding held on CPU.
Two others did not: burstiness as a marker of risk, and CPU and memory failing on
different workloads. The second was a direct product of how the classes were designed,
as the last point above feared.

### The production traces have limits of their own

- **Age and origin.** 2011 and 2018, two companies, no Kubernetes. The agreement
  between two such different clusters is encouraging, but it is agreement between two.
- **Selection.** Only services observed for at least 95% of the period with a constant
  request. Short-lived and frequently resized workloads are absent, and the latter are
  probably the harder ones.
- **Censoring.** 38% of Alibaba's memory outcomes cannot be resolved. The reported
  lower bounds are certain; where in the interval the truth lies is not known.
- **Resolution.** 5-minute averages for CPU. The hidden-peak analysis shows that
  judging by peaks instead would change the picture drastically.
- **A failure is defined on resources.** Whether anyone would have noticed is not in
  the data.
- **The revised default was chosen with sight of these traces.** Selection and test used
  different services but the same clusters and period. A third trace would be a stronger
  test.

### The burstiness threshold was tuned on this population

The previous default withheld CPU reductions above a burstiness of 20, a value chosen
because it separated one failing class from nine others. This document called it the
most overfitted parameter in the project. Tested on production traces, it removed 18%
and 3% of the failures it was meant to prevent. It is no longer part of the default.

---

## Internal validity

### The replay model is a model of Kubernetes, not Kubernetes

**CPU.** The replay treats the CPU request as a ceiling, which models a fully
contended node. On a node with spare capacity a container freely exceeds its
request, and the reported CPU violation rates are therefore an **upper bound**.
The direction of the bias is known and stated; its magnitude depends on cluster
utilisation, which this study does not model.

The alternative assumption was rejected for a methodological reason rather than a
conservative one: if requests never constrain, CPU under-provisioning has no
measurable consequence and RQ2 becomes unanswerable. But this means the CPU
findings apply most directly to busy clusters, which is also where cost
optimisation is most often pursued.

**Tested since.** The [live experiment](live.md) put this assumption on a real node. Under
contention a container got roughly its share when moderately short of CPU, and up to 2.3
times as much when far short. On an idle node the request had no effect. It also showed what the model
leaves out: requests that barely cover the work still produce long queues.

**Memory.** Replay sets limit = request (Guaranteed QoS). For Burstable pods
without a memory limit, a container is killed only under node pressure, so the
reported OOM rates are again an **upper bound**. Findings are exact for Guaranteed
pods.

**OOM counting.** The two-minute cooldown is a stand-in for crash-loop backoff.
Real backoff is exponential and depends on restart history, so absolute OOMKill
counts should be read as ordinal rather than as predictions of incident volume.
Comparisons between strategies, which all use the same model, are unaffected.

### Sampling resolution bounds what is observable

All traces are generated and replayed at 30-second resolution. Demand excursions
shorter than 30 seconds are not representable, so the study **cannot** observe the
failure mode of a workload whose peaks are sub-scrape-interval — which is
precisely the regime where percentile policies are most dangerous. The spiky class
approximates this with 30-second bursts, which is the finest structure the
resolution admits.

This is a real limit on the strength of Finding 2.3: the finding says no
percentile short of the maximum is safe at *this* resolution, and finer-grained
workloads would make the situation worse, not better.

### Ground truth and recommendation share a code base

The demand trace and the engine's statistics are computed by different
implementations (`internal/simulator/mathutil.go` versus `internal/stats`) on
purpose: a bug in a shared percentile estimator would affect the recommendation
and the reference it is scored against identically, the errors would cancel, and
the experiment would report success. The two are cross-checked against each other
(`TestGroundTruthPercentilesAgreeWithStatsNearestRank`) and the engine's estimator
is checked against numpy reference values.

This mitigates but does not eliminate the risk: both implementations share the
author, and a conceptual error — as opposed to a coding error — would appear in
both.

### The author selected the evaluation metrics

The feasibility constraint (zero OOMKills, ≤1% unserved CPU work) is a choice, and
a different constraint would change which configurations are feasible and
therefore which strategy "wins". The thresholds are varied in the sensitivity
analysis and the raw metrics are reported alongside the constrained ones so a
reader can apply their own constraint to the published data.

---

## Construct validity

### "Savings" measures allocation, not spend

The cost model prices reserved CPU and memory at a per-unit rate derived from an
instance price. It does not model node granularity, bin packing, autoscaler
behaviour, commitments, Spot, or the managed control plane. **Every savings figure
in this study is an upper bound on realisable spend reduction**, and the gap can be
large: freeing 200m across twenty pods saves nothing at all unless it lets the
cluster run one fewer node.

The savings figures are therefore best read *comparatively* — strategy A against
strategy B under an identical model — rather than absolutely. Comparative claims
are robust to the pricing assumption because it cancels; absolute ones are not.
See [docs/cost-model.md](../docs/cost-model.md).

### The CPU/memory price split is an assumption

Per-unit rates come from splitting an instance price 70/30 between CPU and memory.
There is no ground truth for this: providers sell machines, not separable
resources. The split shifts the *relative* weight of CPU and memory savings, which
means it could affect which resource a strategy appears to help most. It does not
affect the reliability findings, which contain no pricing at all.

### Utilisation is not performance

*The [live experiment](live.md) shows how large this gap is: at a request 10% above nominal
demand, a contended service answered 4% of requests within 100 ms.*

The study measures throttling and kills, which are proxies for what operators
actually care about: latency and error rates. A workload can be throttled without
violating its SLO, and can miss its SLO without being throttled. The mapping from
unserved CPU work to user-visible latency is not modelled, and the 1% threshold in
the feasibility constraint is a plausible operating point rather than a measured
one.

---

## Statistical conclusion validity

### Ten seeds is few

Ten realisations per condition supports interval estimation of medians and no
more. Effects smaller than the reported intervals are not resolvable, and the
1.2-percentage-point difference in Ablation C sits close to that limit — which is
why [results.md](results.md) describes it as modest rather than as a clear win.

### No significance testing, deliberately

Stated fully in [methodology.md](methodology.md). In short: with thousands of
conditions any p-value would be both underpowered per comparison and hopelessly
multiple-compared across them, and because the seeds are draws from an
author-chosen generative model, significance would be a statement about the
simulator's parameters rather than about workloads.

A reader should therefore **not** read the bootstrap intervals as hypothesis
tests. They describe variation across realisations of a synthetic process.

### Conditions are not independent observations of anything real

Each condition shares its trace with other conditions evaluating different
strategies on the same seed — which is intentional, since paired comparisons are
stronger — but it means the 49,800 records are not 49,800 independent samples. The
effective sample size for any single comparison is the number of seeds, which is
ten.

---

## What would most change the conclusions

Ranked by expected impact:

1. **A live deployment** with real latency measurement. Would replace the throttling
   proxy with the outcome that matters and test the replay model directly.
2. **A recent trace from a Kubernetes cluster** that links OOM kills to containers.
   Would resolve the memory interval.
3. **A third, independent trace** for the revised default, which was selected on part of
   the two used here.
4. **Finer sampling resolution.** Would test whether Finding 2.3 strengthens as
   peaks get shorter, as the reasoning predicts.
5. **Cluster-level cost modelling** with bin packing and autoscaling. Would convert
   allocation savings into spend estimates and is the difference between an upper
   bound and a forecast.
