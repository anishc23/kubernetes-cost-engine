# Audit, December 2026

A review of the repository at commit `77123e6`, before the external-validation
work. Its purpose was to find what was wrong, not to summarise what was good. The
last column says what was done.

## Reproducibility

All ten experiments were re-run and compared byte for byte with the committed
files. **Every one of the 49,800 records was identical.** The published numbers are
what the code produces.

## Defects

The code was compared with its documentation, claim by claim. Each defect was
first reproduced by a failing test.

| | Defect | Consequence | Status |
|---|---|---|---|
| 1 | Usage was summed over replicas and compared with a per-pod request | An N-replica workload was sized at about N times its need. The demo workloads mostly had one replica, so the end-to-end test passed. | Fixed |
| 2 | Apply mode had configuration, RBAC, documentation and a log line, but nothing called it | A documented feature did not exist | Implemented |
| 3 | A Prometheus outage replaced the last good snapshot with an empty one | The API reported a cluster with nothing in it. The documentation said the opposite. | Fixed |
| 4 | The snapshot kept every raw sample until the next cycle | 662 MB at 1,000 workloads, above the chart's 512Mi limit | Fixed: 2.2 MB |
| 5 | Workload names containing a dot produced invalid PromQL | Those workloads could never be analysed | Fixed |
| 6 | The throttling ratio divided by at least 1 | Throttling was understated for mostly idle containers | Fixed |
| 7 | 15 reachable vulnerabilities in the Go standard library | Outdated toolchain, no scanning | Fixed, now scanned in CI |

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

## What was considered and declined

| Proposal | Why not |
|---|---|
| Informers, leader election, a work queue, a database | None addresses the measured constraint ([scalability.md](scalability.md)) |
| Neural forecasting | No evidence that it would beat a calibrated percentile by enough to matter |
| Live cloud pricing | Precision in the price of an estimate that is an upper bound; rates can be configured |
| Azure VM traces | CPU only, no memory usage ([datasets.md](../research/datasets.md)) |
| Validation on a live production cluster | None is available. It remains the largest gap. |
