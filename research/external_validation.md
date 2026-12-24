# External validation on production traces

The original study scored right-sizing methods on ten synthetic workload classes.
This one repeats the questions on usage histories of **2,558 jobs from a Google
cluster and 4,146 applications from an Alibaba cluster**, workloads nobody designed
for the purpose.

The hypotheses, metrics and rejection rules were
[fixed beforehand](external_validation_protocol.md). Tables behind every number are
in `analysis/tables/trace_*.csv`; `make traces-analysis` regenerates them.

## Summary

1. **The CPU default this project shipped was not reliable.** "100% feasible" on
   synthetic workloads, it was too small for 5.2% of Google's jobs and 13.1% of
   Alibaba's applications.
2. **The choice of statistic matters more than the safety margin.** When every
   statistic is given the margin it needs to fail equally rarely, the observed
   maximum reserves the least, for both resources in both traces. On Google's CPU
   data, p95 needs a margin of 5.1 and ends up reserving 51% *more* than was
   declared. The maximum saves 54%.
3. **A new default follows from that:** CPU maximum × 1.10. On services not used to
   choose it, failures fell from 4.4% to 2.0% (Google) and from 12.8% to 4.1%
   (Alibaba), for 1.4 and 4.9 points of the savings.
4. **Two findings of the synthetic study do not survive.** The burstiness gate
   prevents almost no failures, and CPU and memory problems tend to occur on the
   *same* services, not on different ones.
5. **Much of the memory question cannot be answered from usage data.** 38% of
   Alibaba's applications touched their memory limit during the evaluation period.
   What they needed is unknown.

6. **Failure here means too little capacity, not slow responses.** A later
   [live experiment](live.md) found that on a busy node a service needs roughly twice its
   average CPU demand to respond promptly, far more than any default here gives it.

## How to read the results

A method turns four days of history into a request. It **fails** on a service if the
following two days needed more: for CPU, if over 1% of the work would have gone
unserved; for memory, if usage exceeded the request even once.

In Google's trace usage could exceed the request, so failures are observed. In
Alibaba's it could not. A service that hit its limit might have needed any amount
more, so results there are intervals: from certain failures to certain failures plus
unresolved cases. For CPU the interval is negligible. For memory it is wide.

Savings are the share of total declared capacity given back. They are not money.

![Savings against failures](../analysis/figures/fig12_trace_tradeoff.png)

## The policies

| | | Saved (95% interval) | Fails (95% interval) |
|---|---|---:|---:|
| **Google, CPU** | default at protocol time | 48.7% [45.2, 52.4] | 5.2% [4.4, 6.2] |
| | revised default | 47.5% [43.7, 51.3] | 2.5% [1.9, 3.1] |
| | VPA | 67.9% [65.2, 70.7] | 15.0% [13.7, 16.5] |
| | perfect forecast | 70.7% | 0% |
| **Google, memory** | default (unchanged) | 28.2% [25.2, 31.4] | 2.1% [1.6, 2.7] |
| | VPA | 33.5% [30.7, 36.5] | 3.8% [3.1, 4.6] |
| | perfect forecast | 47.7% | 0% |
| **Alibaba, CPU** | default at protocol time | 85.0% [84.0, 85.9] | 13.1% [12.1, 14.2] |
| | revised default | 80.1% [79.4, 80.8] | 4.3% [3.8, 5.1] |
| | VPA | 90.8% [90.3, 91.2] | 32.3% [30.9, 33.7] |
| | perfect forecast | 89.3% | 0% |
| **Alibaba, memory** | default (unchanged) | 7.7% [6.0, 9.5] | 0.6% to 38.5% |
| | VPA | 14.5% [12.8, 16.1] | 1.7% to 39.5% |
| | perfect forecast | 28.2% | 0% to 38.1% |

"VPA" is the target computed by the Vertical Pod Autoscaler's default settings. Two
points of context:

- **Doing nothing also fails.** 11% of Google's jobs exceeded their *declared* CPU
  request by more than the threshold, and 11% their memory request.
- **VPA is not worse, it is aimed elsewhere.** It saves more and fails more, by
  design: the 90th percentile accepts brief excursions, and VPA corrects itself
  continuously, which a one-shot evaluation gives it no credit for. For Google's
  memory, a maximum-based policy with margin 1.15 saves 34.2% and fails for 3.5%,
  almost exactly VPA's position.

## The hypotheses

Each was tested per trace and, where applicable, per resource: 40 tests, of which 27
supported the hypothesis.

| | Hypothesis | Google | Alibaba |
|---|---|---|---|
| H1 | The reliability constraint reverses the strategy ranking | held | CPU held, **memory refuted** |
| H2 | A margin cannot rescue a statistic that misses the event | held, weakly | **refuted** |
| H3 | The observed memory maximum is not a bound | held: fails 24.4% | held: 14.3% to 51.0% |
| H4 | Burstiness above 20 marks where p99 × 1.25 fails | **refuted** | **refuted** |
| H5 | The shipped default is reliable (≤5%) | CPU **refuted**, memory held | **refuted**, memory unresolved |
| H6 | CPU and memory fail on different containers | **refuted** | **refuted** |
| H7 | Longer history is more reliable | held | held |
| H8a | A conformal margin holds for other services | held | CPU **refuted**, memory held |
| H8b | … and later in time | held | CPU **refuted**, memory held |
| H8c | … but does not transfer between traces | CPU **refuted**, memory held | CPU held, memory **refuted** |
| H9 | VPA saves more and fails more than the default | held | held |
| H10 | Summing over replicas oversizes requests | held | held |

### What was confirmed

**The reliability constraint reverses the ranking (H1).** On CPU, the median (p50)
saves the most on both traces and fails for 45% and 94% of services. Once failed
reductions earn nothing, p95 leads on Google and the maximum on Alibaba. The
mechanism found in simulation is real.

**The maximum is not a bound (H3).** Sized to the largest value in four days, a
quarter of Google's jobs exceeded it in the next two.

**Longer history helps (H7),** steeply at first. For Google's memory, failures drop
from 12.4% with 6 hours of history to 2.1% with 4 days and 0.9% with 12. Savings
fall as well, from 37% to 23%.

**Replicas must not be summed (H10).** Summing the usage of three or four replicas
produced requests 3.5 to 4.8 times the need. The envelope over replicas gave 1.25 to
1.6 times. Pooling their samples was slightly cheaper for CPU but failed 1.4 to 1.7
times as often.

### What was refuted

**The burstiness gate (H4)** was called this project's most overfitted parameter
before the test, and it was. It removed 18% of the failures on Google and 3% on
Alibaba. The reason is instructive: it guards against peaks a percentile misses, but
74% and 97% of the failures happened at burstiness below the threshold. On Google
43% of them, and on Alibaba 38%, needed more than *anything* in the fitted history.
Those services had changed, and no statistic of the past could have covered them.

**CPU and memory failing on different services (H6)** was an artefact of the
synthetic catalogue, whose classes were built to stress one resource at a time. In
production, failures coincide 2.5 and 2.0 times more often than chance. A service
that changes tends to change in both. Separate policies per resource remain
justified by their different consequences, not by this argument.

**A margin can rescue a poor statistic (H2)** on real workloads, unlike in
simulation, but at a price: p95 × 2.0 is as safe as maximum × 1.25 on Alibaba and
asks for 45% more memory than was declared.

## The statistic matters more than the margin

*Exploratory: this comparison was designed after seeing the results above. To keep
it honest, margins were set on one half of the services and judged on the other.*

Comparing "p95 × 1.15" with "maximum × 1.25" mixes two choices. Here each statistic
gets whatever margin makes it fail for 5% of services, so that only the cost
differs:

![Cost at equal reliability](../analysis/figures/fig15_equal_reliability.png)

The maximum is cheapest in all four cases, also against the mean plus three standard
deviations, a rule in the spirit of SHOWAR ([related work](related_work.md)). The gap is large for Google's CPU (54%
saved against 27% for p99), and small for Alibaba's memory (21% against 20%, with
overlapping intervals).

The explanation is that services differ in how far their peaks stand above their
percentiles. A margin on p95 must be large enough for the most uneven services and
is then paid by all of them. The maximum already contains each service's own peak,
so the margin only has to cover change over time.

This reverses a common intuition. Percentiles look economical because they are
usually compared at the same margin, not at the same reliability.

### The revised default

CPU maximum × 1.10, without the burstiness gate, was picked on half 0 of the
services.

| Half 1 (held out) | Saved | Fails |
|---|---:|---:|
| Google: previous default | 47.7% | 4.4% [3.4, 5.7] |
| Google: **revised** | 46.3% | **2.0%** [1.4, 3.0] |
| Alibaba: previous default | 84.5% | 12.8% [11.5, 14.4] |
| Alibaba: **revised** | 79.6% | **4.1%** [3.4, 5.1] |

On the synthetic benchmark, where demand is known, it is feasible in all 100
conditions with a median saving of 35.7%, against 33.7% for its predecessor
(`experiments/configs/validate_revised.yaml`).

## Can a margin be calibrated instead of chosen?

`internal/calibrate` sets the margin from history: find the margin each service
would have needed, and take the quantile that leaves the desired share uncovered.
Split conformal prediction guarantees that rate *on average*, if new services
resemble the old ones.

![Coverage of conformal margins](../analysis/figures/fig13_conformal_coverage.png)

- **Across services in the same period, it works.** One pre-registered test failed
  (Alibaba CPU: 6.4% at a 5% target). Over 500 random splits the average was 4.9%,
  as the theory says, with a standard deviation of 0.7 to 0.9 points. The
  rejection rule ignored that variation, which was a flaw in the protocol.
- **Forward in time, mostly.** It stayed within target for Google and for Alibaba's
  memory. For Alibaba's CPU it did not: 13.9% at a 10% target, far beyond sampling
  noise. Usage had shifted between the two periods.
- **Across clusters, unpredictably.** A margin from Google used on Alibaba's CPU
  failed for 24% at a 10% target. In other directions it was merely wasteful.

So a margin should be calibrated on the cluster where it is used, recalibrated often,
and not treated as a guarantee. That is how the optional
`calibration` setting works. It is off by default.

## Where the misses fall

Request divided by need, for services whose need is known. "Over" describes requests that
sufficed, "under" those that did not.

| | | Over: median | Over: 90th pct. | Under: share | Under: median |
|---|---|---:|---:|---:|---:|
| Google, CPU | declared | 8.3× | 57× | 14% | 0.67× |
| | revised default | 1.7× | 5.8× | 3.1% | 0.37× |
| | VPA | 1.4× | 2.4× | 19% | 0.45× |
| Google, memory | declared | 2.2× | 18× | 11% | 0.91× |
| | revised default | 1.3× | 2.2× | 2.2% | 0.86× |
| | VPA | 1.2× | 2.0× | 4.0% | 0.87× |
| Alibaba, CPU | declared | 18× | 44× | 0% | |
| | revised default | 2.0× | 4.7× | 4.4% | 0.63× |
| | VPA | 1.2× | 1.3× | 33% | 0.69× |

The revised default fails seldom but, on CPU, badly: a typical miss on Google covers only
37% of the need. Those are services that changed, not ones that were slightly
underestimated. Memory misses are small, typically within 15% of enough.

Computing any of these recommendations takes about 0.2 ms per container for a week of
one-minute samples, VPA's included, so cost of computation does not separate them.

## Two limits on any such recommendation

**Recommendations go stale.** Fitted once on Google's trace and left alone, the
memory default was too small for 2.3% of jobs after one day, 5.8% after four and
15.1% after ten.

![History and staleness](../analysis/figures/fig14_trace_windows.png)

[drift.md](drift.md) follows policies day by day and tests whether change detection or
adaptive margins help. They hardly do.

**Averages hide peaks.** Everything above judges CPU on 5-minute means, which is
what `rate()` produces. Judged on the peak within each 5 minutes, the protocol-time
default would have been too small for 92% of Google's jobs and 74% of Alibaba's
applications. That is an upper bound on trouble, because it treats every five minutes
as if its peak had lasted throughout, and brief contention often goes unnoticed. But
a latency-sensitive service should not be sized from 5-minute averages.

## From capacity to machines

Packing each population onto identical machines, before and after:

| | Capacity freed (mean of CPU and memory) | Machines freed |
|---|---:|---:|
| Google, revised default | 37.8% | 45.5% |
| Google, perfect forecast | 59.2% | 62.8% |
| Alibaba, revised default | 43.9% | 63.5% |
| Alibaba, perfect forecast | 58.7% | 72.0% |

Machines freed can exceed capacity freed because each population fills up on one
resource first, CPU here, and that is the one with the most slack. These figures assume that
machines are filled strictly by request. Both operators overcommit, so much of this
capacity was already in use by others. It is not an estimate of what either could
have saved.

## Departures from the protocol

- The comparison at equal reliability, the revised default, the random splits, the
  analysis of failure causes and the packing were added after the hypotheses had
  been evaluated.
- The rejection rule for H8 did not allow for variation between splits (see above).
  The verdicts are reported as the rule gives them.
- "Default" in the hypotheses means the policy shipped when the protocol was written.
  It is frozen in `tracestudy.ProtocolPolicy`.

## What this does not show

- **The traces are old:** 2011 and 2018, from two companies. Neither is a Kubernetes
  cluster.
- **Only long-lived services were selected:** observed for at least 95% of the period
  with a constant request. Nothing here applies to batch jobs.
- **A failure is a request that was too small, not an outage.** Neither trace records
  latency, errors or which containers were OOM-killed.
- **Alibaba's peaks are underestimated,** because only part of its samples were
  downloaded, and its values are whole percentages.
- **High memory use is weak evidence of need.** Most of Alibaba's latency-critical
  applications run on Java, whose heap tends to fill what it is given.

More in [datasets.md](datasets.md) and [threats_to_validity.md](threats_to_validity.md).
