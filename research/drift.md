# Following workloads through time

The [external validation](external_validation.md) judged each recommendation once. This
study replays policies day by day on the same traces, with a fixed
[protocol](drift_protocol.md): 25,580 service-days for Google and 16,584 for Alibaba.
Tables: `analysis/tables/trace_drift.csv` and `trace_drift_hypotheses.csv`.

**Result:** the plain policy, the maximum of the last four days recomputed daily, was
not meaningfully improved by change detection or by adapting margins online. Seven of
the sixteen tests supported their hypothesis.

![Policies followed day by day](../analysis/figures/fig16_drift.png)

| Failing service-days (reserved, of declared) | Google CPU | Google memory | Alibaba CPU | Alibaba memory* |
|---|---:|---:|---:|---:|
| static | 3.6% (55%) | 3.1% (72%) | 3.3% (21%) | 1.2% (93%) |
| **daily** | 3.1% (51%) | 2.5% (71%) | 2.9% (20%) | 0.5% (92%) |
| shift-aware | 2.9% (54%) | 2.3% (72%) | 2.8% (21%) | 0.4% (94%) |
| adaptive conformal, 5% target | 4.9% (49%) | 5.0% (65%) | 6.1% (17%) | 8.0% (76%) |
| VPA | 17.6% (32%) | 3.6% (66%) | 27.1% (9%) | 0.9% (87%) |

*Certain failures. A further 36% of Alibaba's memory service-days are unresolved.

## The hypotheses

**D1, recomputing daily halves failures: refuted in three of four cases.** It removed 14%
of failures for Google's CPU, 21% for its memory and 12% for Alibaba's CPU; only for
Alibaba's memory did it remove more than half. By construction, every failure of a
maximum-based policy is demand above everything seen in the last four days. Looking more
often helps with the days after a change, not with the day it happens.

This does not contradict the finding that recommendations go stale. That study counted a
service as failed if it failed at any time in ten days, this one counts single days.

**D2, a change-point rule is worth having: technically supported in three of four cases,
practically not.** No margin on the 0.05 grid was at least as good on both measures, but
the figure shows the rule sitting on the curve that a slightly larger margin traces. It
adds a mechanism and buys nothing that a number would not.

**D3, adaptive conformal margins hold their target: supported for Google, refuted for
Alibaba** (6.1% and 8.0% against 5%). Adapting the target changed the failure rate by at
most 0.3 points compared with plain daily calibration. Four days, all Alibaba offers, are
too few for the feedback to act.

**D4, daily recomputation is stable enough: refuted in three of four cases.** Requests
changed by 10% or more on 11% to 26% of service-days (7% for Alibaba's memory). The median
change was a factor of 1.2 to 1.4. Calibrated margins were worse, up to 73% of
service-days, because the margin itself moves every day.

## Consequences

- **The engine gains no change detector.** It was tried and did not pay for itself.
- **Do not apply every new recommendation.** Each change restarts pods. Apply mode's
  cooldown exists for this reason and should be longer than its default of a day unless
  churn is acceptable.
- **Calibration is better run rarely than daily.** The deployed version rounds margins up
  to steps of 0.05, which damps but does not remove their movement. It stays off by
  default.
- **Reliability beyond this has to come from elsewhere:** headroom at the node, in-place
  resizing that reacts within minutes, or knowledge of planned changes. Usage history
  does not contain the day on which a service will change.

## Limits

These are the traces that motivated the study, so it is not independent confirmation.
Ten and four days are short, and margins, thresholds and γ were set once and not tuned.
A better change detector may exist; what can be said is that the failures it would have to
prevent occur on days that look normal until they are not.
