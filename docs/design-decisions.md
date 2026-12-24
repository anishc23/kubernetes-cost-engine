# Design decisions

Each entry gives the choice, the alternative, and what would change the answer.
The structure of the system is described in [architecture.md](architecture.md).

## One engine for production and research

The simulator, the trace study and the deployed service call the same
`Engine.Recommend`. A separate research prototype would have been quicker to vary,
but its results would describe code nobody runs. The constraint has paid for
itself: the experiments refuted the default policy, and fixing the engine fixed
the product.

## Size requests from the busiest replica

A request applies to each pod, so usage must be reduced to one per-pod series. The
queries take the maximum over pods at each instant.

- **Sum** compares the whole workload with one pod's request. The project did this
  until December 2026. It oversized an N-replica workload by about N, always in
  the safe direction, which is why no failure exposed it.
- **Average** hides a hot replica.
- **Pooling** all samples is the most faithful but returns N times the data.

The [trace study](../research/external_validation.md) compares all four.

## Safety rules separate from statistics

Strategies see only the statistics of the series. Gates see evidence and the
current request, and can never leave a target below both the proposal and the
current value. That makes each gate's contribution measurable: the raw target is
reported next to the gated one.

## A constraint, not a score

A weighted score of savings and risk needs an exchange rate between dollars and
OOM kills. Whoever picks the weight picks the winner. The project fixes a
reliability constraint and maximises savings within it, so that disagreement is
about a stated threshold.

## Margins from backtests, as an option

A fixed safety factor is a guess about how much next week exceeds last week. With
calibration enabled, the optimizer measures it on the cluster's own workloads and
picks the margin that would have failed for at most a chosen share of them
(`internal/calibrate`).

Conformal prediction was preferred to a forecasting model because it needs no
distributional assumption, has one parameter with an operational meaning, and can
be explained in a sentence. It gives an average guarantee over workloads and
assumes the future resembles the backtest. It is off by default: a cluster with
fewer than 19 workloads cannot support a 5% target, and margins that move by
themselves should be a deliberate choice.

## No change detector, and no online adaptation

Many failures on production traces came from services that moved to a new level, so
detecting such moves looked like the obvious next feature. It was [tested](../research/drift.md)
before being built into the engine. A change-point rule did no better than a slightly
larger margin, and adapting margins online did no better than recalibrating. The failures
that remain happen on the day of the change, when history still looks normal. The engine
stayed as it was.

## No machine learning

A learned predictor would have to beat a percentile with a calibrated margin, on
unseen workloads, by enough to justify a model lifecycle inside an infrastructure
component. The [trace study](../research/external_validation.md) does show room between the calibrated
policy and a perfect forecast. But the failures left over come on days that give no
warning in the usage data, which is all such a model would see. Independent work found that
LSTM forecasts of cloud usage largely repeat the previous value (Christofidi et al., SoCC
2023).

## Apply mode is a separate package

The engine says what size the evidence supports. `internal/apply` decides whether
to act on it now: opt-in label, risk level, step size, per-cycle budget and
cooldown. Keeping them apart means experiments measure recommendations rather than
rollout policy, and the rules can be tested without a cluster.

The cooldown timestamp lives in an annotation on the workload. In memory it would
be lost on restart; in a database it would need a database.

## Two savings figures

The allocation figure prices every freed millicore. The node figure packs the pods
onto whole nodes and counts what is left over. The first is comparable between
strategies and an upper bound; the second is closer to a bill and moves in steps.
Reporting only the first would flatter the tool.

## Comparing against VPA without depending on it

VPA's target algorithm is reimplemented in about 120 lines, and a separate Go
module checks it against the upstream code on 300 random histories. Importing VPA
directly would have added its dependency tree to the optimizer. Reimplementing it
without the check would have left the comparison open to doubt.
