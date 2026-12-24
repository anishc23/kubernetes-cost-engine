# Research Summary

*A one-page statement of the research contribution, suitable for a research
group application or as the opening of a longer conversation.*

---

## The question

Kubernetes reserves cluster capacity according to *declared* resource requests
rather than observed usage. Operators systematically over-declare, for a rational
reason: under-declaring fails immediately and visibly (throttling, or an OOMKill),
while over-declaring fails slowly, diffusely, and on someone else's budget.
Automated right-sizing is the obvious correction, and several mature
implementations exist.

This project addresses a prior question that the existing tools do not answer:

> **How would you know whether a right-sizing recommendation was good?**

## Why that question is hard

The usage data available to evaluate a recommendation is **censored by the
configuration being evaluated**.

If a CPU request is too low, the container is throttled, so measured usage sits
*at* the request rather than above it — the evaluation reports full utilisation
and no violation for a configuration that degraded the service. If a memory limit
is too low, the container is killed, and its working-set series tops out at
exactly the limit that killed it.

The measurement is therefore biased, not merely noisy, and it is biased most
severely in precisely the cases where the configuration is wrong. Comparing a
recommendation against measured usage cannot distinguish "the recommendation was
correct" from "the recommendation suppressed the evidence that would have
falsified it".

A corollary with practical consequences: an iterative right-sizing loop that
reduces a request, observes usage under the reduced request, and reduces again is
reading its own interference as evidence of over-provisioning.

## Approach

Separate demand from observation using a generative model:

- **Demand** is what the workload wants, independent of any configuration.
- **Observation** is demand after the deployed configuration has interfered with
  it — which is what a monitoring system records.

The recommendation engine sees only the observation, over a *fitting window*. Its
output is then replayed against uncensored demand over a **held-out evaluation
horizon** it never saw. Scoring on the fitting window would measure how well a
percentile describes the data it was computed from, which is arithmetic rather
than a result.

Ten workload classes were designed with distinct generative structure, calibrated
so that their peak duty cycles span three regimes: peaks visible to both p95 and
p99, visible only to p99, and visible to neither. That calibration is asserted by
tests, so a change that collapsed the regimes fails the build rather than silently
invalidating the workload-class findings.

## Principal findings

Across 49,800 scored conditions:

1. **An explicit reliability constraint reverses the ranking of strategies.**
   Mean- and median-based policies lead on raw savings (69%) and deliver *zero*
   savings that survive the constraint. Evaluating cost reduction without measuring
   what it cost does not merely overstate the benefit; it inverts the ordering.

2. **No percentile short of the maximum is universally safe.** The safe percentile
   is determined by the workload's peak duty cycle — a property of the workload
   that the strategy cannot observe. Any fixed percentile recommendation is
   therefore a bet on the workload population it will encounter.

3. **The observed maximum is an estimate, not a bound.** Sizing memory to the
   maximum of the fitting window survived only 47% of held-out horizons. Extreme
   value statistics is the right framing, and it is largely absent from production
   right-sizing tooling.

4. **A safety margin cannot repair a statistic that structurally excludes the
   event it must cover.** Memory p95 plateaus at 90% survival even at a 2.0×
   margin, because on one workload class p95 of the working set is ~27% of its
   peak. Increasing a multiplier is the usual response to an occasionally-unsafe
   policy; it works only when the statistic is close to the event.

5. **CPU and memory fail on different workloads**, not merely to different
   degrees, which constrains any unified policy to the union of both failure sets.
   This one did not survive the test on production traces, below.

## Methodological commitments

- **The experiments exercise the deployed engine.** Production and research modes
  share one recommendation code path; only the data source differs. Findings are
  therefore statements about the shipped system rather than about a prototype.
- **The evaluation could produce unwelcome results, and did.** The project's own
  default policy was refuted by its own experiments and replaced with an
  evidence-derived one. An ablation that turned out to be incapable of observing
  the component it ablated is reported as such, with the design flaw diagnosed.
- **No significance testing**, with the reasoning stated: the seeds are draws from
  an author-chosen generative model, so a significant difference would describe the
  simulator rather than workloads. Effect sizes with bootstrap intervals answer the
  question that can actually be answered.
- **The most overfitted parameter was named, tested and removed.** A burstiness threshold
  tuned on ten synthetic classes prevented almost no failures on production traces.

## What is claimed, and what is not

**Claimed:** an evaluation methodology, a reproducible benchmark, and an empirical
study. The algorithms evaluated are standard statistics; percentile-based
right-sizing with asymmetric CPU/memory handling is the Vertical Pod Autoscaler's
design, not this project's.

**Not claimed:** a novel algorithm, superiority over existing tools, or results from a
live production cluster. The latency experiment used a synthetic service on a test cluster.

## On production workloads

The questions were then repeated on usage histories of 2,558 jobs from a Google cluster
and 4,146 applications from an Alibaba cluster, with hypotheses and rejection rules
committed beforehand ([report](../research/external_validation.md)).

- **What transferred:** the reversal of the ranking (for CPU), the maximum not being a
  bound, and longer history being more reliable.
- **What did not:** burstiness as a marker of risk, and finding 5 above. In production,
  CPU and memory failures coincide 2 to 2.5 times more often than chance.
- **What was new:** at equal reliability, the observed maximum reserves less than any
  percentile, for both resources on both traces. The choice of statistic matters more
  than the margin.
- **What cannot be known:** where usage is capped, demand is unobserved. Failure rates
  are therefore intervals, and for Alibaba's memory a wide one: 0.6% to 38.5%.

## Over time, and as users would feel it

- **Adapting did not help.** Replayed day by day, change detection and margins adapted online
  did no better than a slightly larger margin ([report](../research/drift.md)).
- **Capacity is not responsiveness.** On a contended Kubernetes node, a service with 25% more
  CPU than its nominal demand answered 65% of requests within 100 ms, and needed twice the
  demand to reach 99%. On an idle node, half was enough ([report](../research/live.md)).

## Next step

A CPU criterion based on latency instead of unserved work, and a recent Kubernetes trace that
links OOM kills to containers.
