# External validation: protocol

Written and committed before the study was run on either trace. At this point
only the first file of each trace had been opened, to check its format and read
marginal distributions (request sizes, utilisation quantiles). No recommendation
had been scored. Departures from this protocol are listed in
[external_validation.md](external_validation.md).

## Question

The original study scored recommendations on ten synthetic workload classes
designed by the author. Which of its findings survive on production workloads that
nobody designed for the purpose?

## Data

| | Google ClusterData 2011-2 | Alibaba cluster-trace-v2018 |
|---|---|---|
| Unit | Borg task | container |
| Span used | 14 days | 8 days |
| Usage can exceed the request | yes | no: usage stops at 100% |
| Selection | running at t=0, constant request, observed in ≥95% of steps | request = limit, observed in ≥95% of steps |

One container per job or app enters the main analysis, chosen by a hash of its
identifier, so that a service with thousands of replicas counts once.

## Design

- Everything is normalised to 5-minute steps. Requests and statistics are
  expressed as fractions of the declared request.
- Main split: fit on 4 days, evaluate on the next 2. The fitted data never
  overlaps the evaluation period.
- CPU is fitted on step means and memory on step peaks. Evaluating on the peaks
  hidden inside each step is a separate analysis.
- A request is **feasible** if it leaves at most 1% of CPU work unserved, or
  covers every memory observation. These are the constraints of the original
  study.

**Usage is not demand.** Where usage is capped, a container that touched the cap
might have needed any amount more. A request below observed usage has certainly
failed. A request covering everything observed on a container that touched its cap
is *unresolved*. Failure rates are therefore reported as intervals: certain
failures, up to certain failures plus unresolved cases.

## Hypotheses and what would refute them

| | Hypothesis (source in the original study) | Refuted if |
|---|---|---|
| H1 | The reliability constraint reverses the strategy ranking (2.1) | the strategy saving most at margin 1.15 is also the one with most feasible savings |
| H2 | A margin cannot rescue a statistic that excludes the event (3.2) | p95 memory at margin 2.0 is feasible as often as max at 1.25 |
| H3 | The observed memory maximum is not a bound (3.1) | max at margin 1.0 is feasible for ≥95% of containers |
| H4 | Burstiness above 20 marks the workloads where p99 × 1.25 fails (default policy) | the gate removes less than half of the failures of p99 × 1.25 |
| H5 | The shipped default is reliable | it is feasible for <95% of containers, for either resource |
| H6 | CPU and memory fail on different containers (4.1) | failures of p95 × 1.15 coincide more than independence predicts by a factor of 2 |
| H7 | Longer observation windows are more reliable (6.2) | feasibility of the default at 4 days is not above that at 6 hours |

New questions, for methods the original study did not contain:

| | Hypothesis | Refuted if |
|---|---|---|
| H8a | A conformal margin calibrated on half the services fails on the other half at no more than its target rate | the lower 95% limit of the failure rate exceeds the target, at α = 5% or 10% |
| H8b | It still holds when calibrated on an earlier period | as above |
| H8c | It does **not** transfer between datasets | the failure rate is within the target in both directions |
| H9 | VPA's default saves more than the shipped default and fails more often | either half is false |
| H10 | Summing usage over replicas oversizes the request; the envelope over replicas does not undersize it relative to pooling | the envelope is feasible less often than pooling |

## Statistics

- Population: containers. Intervals: percentile bootstrap over containers (medians
  and capacity-weighted means) and Wilson (proportions). The two datasets are
  never pooled.
- Savings are reported per resource as capacity-weighted (total request removed
  over total request) and as medians. They are reductions in reserved capacity,
  not in money.
- No significance tests. Each hypothesis has a decision rule above, stated in
  terms of effect size.
- Exploratory findings are labelled as such.
