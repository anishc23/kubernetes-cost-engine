# Drift study: protocol

Committed before the study was run. The [external validation](external_validation.md)
found that about 40% of CPU failures needed more than anything in the fitted history,
and that recommendations go stale within days. This study asks what can be done about
it. The same traces are used, so it is a second look at familiar data, not independent
confirmation.

## Setting

Time moves forward one day at a time. At the start of each day a policy sees only the
past and sets the request; the day is then judged by the same constraints as before.
Google gives 10 such days, Alibaba 4. A new request replaces the old one only if it
differs by at least 10%, as in the engine.

| Policy | Request |
|---|---|
| static | maximum of days 0-3 × margin, never changed |
| daily | maximum of the last 4 days × margin, recomputed every day |
| shift-aware | as daily, multiplied by the ratio of the last day's mean usage to that of the three days before, if above 1.2, up to 2 (a simple change-point rule) |
| VPA | VPA's target from all history so far; its 24 h half-life is an exponentially weighted average |
| conformal | maximum × the margin that would have covered 95% of services yesterday |
| adaptive conformal | as conformal, with the target adjusted daily by how many services failed (Gibbs and Candès 2021, γ = 0.05) |

Margins are the shipped ones, 1.10 for CPU and 1.25 for memory, unless calibrated.

## Measures

Failure rate over service-days (certain failures); capacity reserved relative to the
declared requests; share of service-days on which the request changed; median size of
those changes as |log2 ratio|.

## Hypotheses

| | Hypothesis | Refuted if |
|---|---|---|
| D1 | Recomputing daily at least halves the failures of a static request | the ratio is above 0.5, per trace and resource |
| D2 | The shift rule is worth having | "daily" with some larger margin fails no more often and reserves no more |
| D3 | Adaptive conformal margins hold the 5% target under drift | the average failure rate is outside 4% to 6% |
| D4 | Daily recomputation is stable enough to operate | requests change on more than 10% of service-days |
