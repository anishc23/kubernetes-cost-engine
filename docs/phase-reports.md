# Phase reports

The development brief asked for a report at the end of each phase. The work was done in
phases but not reported that way at the time; these reports were written afterwards, on 24
December 2026, from the commit history, test logs and result files. The brief also asked
for the audit and roadmap before any code was changed. The audit did come first, but it was
not presented for review before the first fixes were made.

## Phase 1: audit

| | |
|---|---|
| Implemented | Comparison of code and documentation; re-run of all ten experiments; fixes for the defects found |
| Changed | Usage taken per replica instead of summed; outages keep the last result; apply mode connected and bounded; raw samples no longer retained |
| Tests | One failing test per defect, then the full suite |
| Results | All 49,800 records identical, byte for byte. Nine defects ([audit.md](audit.md)), two of them found later, while writing the API reference and by the live experiment |
| Remaining | A defect that neither contradicts the documentation nor fails a test would not have been found this way |
| Criteria met | Yes |

## Phase 2: external validity

| | |
|---|---|
| Implemented | Ingestion of the Google 2011 and Alibaba 2018 traces, provenance, protocol committed before scoring |
| Changed | Nothing in the engine |
| Tests | Unit tests on raw-format fixtures; no leakage from the evaluation period; Google files verified by checksum |
| Results | 6,704 services, 1.4 billion rows. 27 of 40 tests supported their hypothesis. The CPU default was too small for 5% and 13% of services |
| Remaining | Two old traces, long-lived services only; 38% of Alibaba's memory outcomes cannot be resolved |
| Criteria met | Yes |

## Phase 3: research advancement

| | |
|---|---|
| Implemented | VPA baseline, comparison at equal reliability, conformal margins, drift study, live latency experiment |
| Changed | CPU default to maximum × 1.10; optional calibration |
| Tests | 300 random histories against upstream VPA; coverage property of the margins; two independent implementations of the calibration agree |
| Results | The maximum is the cheapest statistic at equal reliability. Change detection and online adaptation do not help ([drift.md](../research/drift.md)). [Live experiment](../research/live.md) |
| Remaining | The new default was selected on part of the same two traces |
| Criteria met | Yes. Several results are negative and reported as such |

## Phase 4: systems engineering

| | |
|---|---|
| Implemented | Benchmarks to 10,000 workloads, for the API and against a real Prometheus; bounded retries; namespace-scoped permissions; node packing, autoscaler model and regional prices |
| Changed | Go toolchain and dependencies, clearing 15 reachable vulnerabilities; actions pinned to commits |
| Tests | Race detector, fuzzing, chart tests, end-to-end on two Kubernetes versions |
| Results | 10,000 workloads in 14.5 s at 182 MB peak heap. Recording rules gain 2x, not the order of magnitude claimed before |
| Remaining | The two benchmarks were not combined; no cluster of that size was available. Distributed execution was evaluated and declined ([scalability.md](scalability.md)) |
| Criteria met | Yes, within that limit |

## Phase 5: demonstration

| | |
|---|---|
| Implemented | Release workflow, signed multi-arch image and chart, results explorer, dashboard panels, API reference |
| Tests | Image, chart and CLI fetched without credentials and run; explorer checked in a browser, on a phone-sized screen and in both themes |
| Results | v0.2.0 published on 24 December 2026 |
| Remaining | The demonstration cluster needs Docker and about ten minutes |
| Criteria met | Yes |

## Phase 6: academic maturity

| | |
|---|---|
| Implemented | Problem statement, datasets, protocols, reproducibility guide, related work with a [documented search](../research/literature/README.md) |
| Results | Two 2026 preprints overlap with parts of the project, and the claims were narrowed accordingly |
| Remaining | Nobody outside the project has reviewed it. That is the next step before any submission |
| Criteria met | In substance. "Defensible in front of a professor" can only be judged by one |

## Phase 7: final validation

| | |
|---|---|
| Tests | Unit, race, fuzz, chart, VPA comparison, vulnerability scan, links, end-to-end in CI; synthetic results regenerated and compared |
| Results | See the latest CI run and [project-status.pdf](../career/project-status.pdf) |
| Remaining | A live production deployment |
| Criteria met | Yes for everything that can be checked without users |
