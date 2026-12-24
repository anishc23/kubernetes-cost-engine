# Audit, December 2026

A review of the repository at commit `77123e6`, before the external-validation
work. Its purpose was to find what was wrong, not to summarise what was good. The
last column says what was done.

## Reproducibility

All ten experiments were re-run and compared byte for byte with the committed
files. **Every one of the 49,800 records was identical.** The published numbers are
what the code produces.

## Defects

The code was compared with its documentation, claim by claim. Defects 1 to 6 and 8 were
each reproduced by a failing test first, 7 by a scanner, 9 on a live cluster, 10 in CI and 11 by static analysis.

| | Defect | Consequence | Status |
|---|---|---|---|
| 1 | Usage was summed over replicas and compared with a per-pod request | An N-replica workload was sized at about N times its need. The demo workloads mostly had one replica, so the end-to-end test passed. | Fixed |
| 2 | Apply mode had configuration, RBAC, documentation and a log line, but nothing called it | A documented feature did not exist | Implemented |
| 3 | A Prometheus outage replaced the last good snapshot with an empty one | The API reported a cluster with nothing in it. The documentation said the opposite. | Fixed |
| 4 | The snapshot kept every raw sample until the next cycle | 662 MB at 1,000 workloads, above the chart's 512Mi limit | Fixed: 2 to 3 MB |
| 5 | Workload names containing a dot produced invalid PromQL | Those workloads could never be analysed | Fixed |
| 6 | The throttling ratio divided by at least 1 | Throttling was understated for mostly idle containers | Fixed |
| 7 | 15 reachable vulnerabilities in the Go standard library | Outdated toolchain, no scanning | Fixed, now scanned in CI |
| 8 | The API left out workloads that needed *more* resources, since their savings are negative | The workloads most in need of attention were invisible by default. Found later, while writing the API reference. | Fixed |
| 9 | A container killed for memory was only recognised if the kubelet labelled it `OOMKilled` | The kubelet omitted the label for 3 of 46 kills in the [live experiment](../research/live.md), so the memory of a failing container could have been reduced. Found by that experiment. | Fixed |
| 10 | Apply mode changed one resource as soon as it was decided, restarting the pods and starting the cooldown before the other was | Two restarts a day apart instead of one; the audit log recorded the untouched resource as set to 0. Found by a CI failure. | Fixed |
| 11 | Errors on closing a results file were ignored | A full disk could have left a truncated file that looked complete | Fixed |

Defect 1 is the instructive one. It had tests, but they checked the shape of the
query rather than its meaning, and its error was always on the safe side, so
nothing ever failed.

## Weaknesses in the research

1. **No external validity.** Every finding came from ten workload classes written
   by the person drawing the conclusions.
2. **A threshold tuned and validated on the same data.** The burstiness gate at 20
   separated one failing class from nine others.
3. **No comparison with an existing tool.** VPA was discussed but never measured.
4. **Related work without papers.** Autopilot, the closest published system, was not
   mentioned.
5. **Margins chosen by hand**, with no way to say how often they would fail.

The [external validation study](../research/external_validation.md) addresses all
five.

## Weaknesses in the engineering

1. Scaling claims were expectations. Two were wrong when
   [measured](performance.md): recording rules help by 2x rather than an order of
   magnitude, and 10,000 workloads do not need them.
2. No release, published image, signature or vulnerability scan.
3. Savings only as reserved capacity, with the caveat that this is not money but no
   estimate of the difference.

## Assessment

**Level at the time.** A careful independent project, unusually honest about its limits and
fully reproducible, whose production path had been tested less thoroughly than its
research path. Not yet convincing to a systems researcher, for want of real workloads.

**Strongest research contribution.** The evaluation: separating demand from observation,
scoring on a held-out period, and treating reliability as a constraint.

**Strongest engineering contribution.** One engine shared by production and research, with
safety rules separate from statistics. It made every later finding directly applicable.

**Most promising directions.** Validation on production traces; margins with a stated
failure rate; following workloads that change. All three were pursued
([how they were chosen](../research/research_questions.md#how-they-were-chosen)).

## Roadmap

Ranked by impact relative to effort. "R" serves research, "E" engineering. Written up
after items 1 to 8 were done, to record the reasoning behind their order; it was not
published as a plan beforehand.

| | Improvement | For | Effort | Depends on | Success criterion | Main risk | Outcome |
|---|---|---|---|---|---|---|---|
| 1 | Fix the defects above | E | Low | | A failing test for each, then passing | Changing recommendations users rely on | Done; behaviour changes are in the release notes |
| 2 | Validate on production traces | R | High | 1 | Hypotheses fixed beforehand and judged | Usage mistaken for demand | Done: 27 of 40 tests supported |
| 3 | Compare with VPA | R | Medium | 2 | Baseline equal to upstream on random inputs | An unfair reimplementation | Done: 300 of 300 match |
| 4 | Calibrated margins | R, E | Low | 2 | Failure rate meets its target out of sample | Assumption fails under drift | Done: holds across services, less so over time |
| 5 | Measure scalability | E | Low | 1 | Numbers instead of expectations up to 10,000 workloads | A stand-in hides real latency | Done, also against a real Prometheus |
| 6 | Supply chain and releases | E | Low | 1 | Signed, scanned, publicly pullable image | | Done: v0.2.0 |
| 7 | Savings in whole nodes | E | Low | | Reports zero when no node is freed | Read as a forecast | Done |
| 8 | Results explorer | Both | Medium | 2 | Usable without installing anything | Effort spent on looks | Done |
| 9 | Following workload changes | R | Medium | 2 | Beats a larger margin | No signal in the data | Tested, **not** worth building in |
| 10 | Measure latency on a real node | R | Medium | | The replay model confirmed or corrected | One machine is not production | Done: the CPU margin is too small for latency-sensitive services on busy nodes |
| 11 | Production deployment | R | High | A cluster with users | Failures defined by users' experience | | Open |

## What was considered and declined

| Proposal | Why not |
|---|---|
| Informers, leader election, a work queue, a database | None addresses the measured constraint ([scalability.md](scalability.md)) |
| Neural forecasting | No evidence that it would beat a calibrated percentile by enough to matter |
| Live cloud pricing | Precision in the price of an estimate that is an upper bound; rates can be configured |
| Azure VM traces | CPU only, no memory usage ([datasets.md](../research/datasets.md)) |
| Validation on a live production cluster | None is available. It remains the largest gap. |
