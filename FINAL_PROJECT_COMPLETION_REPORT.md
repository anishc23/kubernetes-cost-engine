# Final project completion report

Kubernetes Cost Optimization Engine, version 0.3.0, 24 December 2026. Anish Choudhury.

Every number below comes from the repository, a CI run or a published artifact. The headline
figures are checked against the data by `make reproduce`.

## 1. Overview

A Go service that recommends CPU and memory requests for Kubernetes workloads from their usage
history, and a study of whether such recommendations can be trusted. The study was done three
ways: in simulation, where demand is known; on production traces from Google and Alibaba, where
it is not; and on a real node, where response times could be measured. All three use the engine
that is deployed.

## 2. Architecture

One process. It lists workloads through client-go, reads usage per container from Prometheus,
and turns it into recommendations. A **strategy** computes a target from statistics only. A
chain of **safety gates** may then hold it back, never cut deeper. Results are published as one
snapshot, served over REST, a CLI and metrics. An optional **apply controller** writes to
workloads that opted in, in bounded steps. Diagrams: [architecture.md](docs/architecture.md).
Alternatives considered and rejected, among them informers, leader election, a queue and a
database: [scalability.md](docs/scalability.md), [design-decisions.md](docs/design-decisions.md).

## 3. Research contributions

The contribution is an evaluation, not an algorithm.

1. **Evaluating under censoring.** Usage is capped by the configuration being judged. In
   simulation, recommendations are scored against generated demand. On traces, failure rates are
   intervals wherever the cap hides the need.
2. **Separating the statistic from the margin.** Methods are compared at equal reliability
   instead of equal margin, which reverses the usual conclusion about percentiles.
3. **A transfer study.** Findings from simulation tested on 6,704 production services, with
   hypotheses and rejection rules committed first.
4. **Two negative results.** Change detection and online margin adaptation do not help. And
   covering CPU demand does not keep responses fast.

Known overlap: percentile targets with separate CPU and memory handling are VPA's design;
conformal prediction has been applied to VM right-sizing (arXiv:2607.24773). See
[related_work.md](research/related_work.md).

## 4. Data and validation

| Study | Data | Demand | Protocol |
|---|---|---|---|
| Simulation | 49,800 conditions, 10 workload classes | known | [methodology](research/methodology.md) |
| External validation | Google 2011: 2,558 jobs. Alibaba 2018: 4,146 applications. 1.4 billion rows | known up to the cap | [committed first](research/external_validation_protocol.md) |
| Drift | the same traces, 42,164 service-days | as above | [committed first](research/drift_protocol.md) |
| Live | 63 latency runs, 105 memory containers | generated | [committed first](research/live_protocol.md) |

Fitting and evaluation periods never overlap. Each service counts once. Google's files were
verified against published checksums. Licences, selection rules and exclusions:
[datasets.md](research/datasets.md). The live experiment was run twice because the first
attempt's instruments were faulty; its protocol says so.

## 5. Main findings

| Finding | Evidence |
|---|---|
| At equal reliability the observed maximum reserves less than any percentile | Four of four cases. Google CPU: 54% saved, against 27% for p99 and −51% for p95. For Alibaba's memory the lead over p99 is within the uncertainty |
| The project's own default was refuted, twice | p95 × 1.15 in simulation; p99 × 1.25 on production traces |
| Its replacement holds on services not used to choose it | Too small for 2.0% (was 4.4%) on Google and 4.1% (was 12.8%) on Alibaba |
| Simulation transfers only in part | 27 of 40 pre-registered tests supported their hypothesis |
| Adapting to change does not pay | 7 of 16 tests supported; neither rule beats a slightly larger margin in practice |
| Capacity is not responsiveness | On a busy node, 25% above nominal demand gave 65% of responses within 100 ms; 99% took twice the demand. On an idle node half was enough |
| Some of it cannot be known | 38% of Alibaba's applications touched their memory limit, so the failure rate there is 0.6% to 38.5% |

## 6. Engineering

Eleven defects were found and fixed since September ([audit](docs/audit.md)), most by checking
the code against its documentation, three by the live experiment, CI and static analysis. The
most instructive: usage was summed over replicas, so an N-replica workload was sized at N times
its need, always on the safe side, which is why nothing failed.

Added: bounded opt-in writes, namespace-scoped permissions, bounded retries, node and autoscaler
estimates, regional prices, an API reference, and a results explorer.

## 7. Performance

Apple M5, Go 1.27.5; details and limits in [performance.md](docs/performance.md).

| Measurement | Result |
|---|---|
| Full cycle, 10,000 workloads, against a stand-in for Prometheus | 14.5 s, 182 MB peak heap |
| Memory kept between cycles, 1,000 workloads | 662 MB before, about 3 MB now |
| Production queries against a real Prometheus on 4 CPUs | 350 to 660 per second |
| API summary, 10,000 workloads | 4 µs in the handler |
| Kubernetes API requests | 4 or 5 per namespace per cycle, whatever the number of workloads |

## 8. Security

- Read-only by default. Changing a workload takes two settings and a label on it. Never limits,
  never `delete`, no access to secrets.
- Non-root distroless image, read-only file system, no capabilities.
- `govulncheck`: 15 reachable vulnerabilities found and cleared, none now; it runs on every push
  and weekly. `gosec` reports nothing beyond file access by the command-line tools and
  non-cryptographic random numbers.
- Actions pinned to commits, base images to digests; releases scanned, signed without a stored
  key, with SBOM and provenance.
- **The API has no authentication.** It is read-only and meant to stay inside the cluster
  ([security.md](docs/security.md)).

## 9. Testing and CI

Every push runs all of these; the release is tagged only on a commit where all passed.

| Job | Covers | Result, 24 December 2026 |
|---|---|---|
| Build and test | formatting, vet, staticcheck, all tests, race detector, 20 s of fuzzing | passed |
| Vulnerability scan | `govulncheck` | nothing reachable |
| Helm chart | lint, rendering, permission tests | passed |
| VPA baseline | 300 random histories against upstream's own code | identical results |
| Reproduce published results | 12 synthetic configurations, 16 tables, 26 quoted figures, on x86 | reproduced; largest numerical difference 5 in 10^13, every decision identical |
| End to end, Kubernetes 1.34 and 1.37 | discovery to recommendation, namespace-only permissions, apply mode, Prometheus outage | passed on both; ready again 6 to 8 s after the outage |

The end-to-end sequence and the benchmarks were also run locally: 10,000 workloads took 14.8 s
with a 198 MB peak, against 14.5 s and 182 MB published, which is the variation between runs.
Statement coverage is 71%, counting `main` packages and measurement tools that have no unit
tests.

Two weaknesses of the tests themselves came up. The check that an idle workload is recommended
a smaller request had been skipped in CI for lack of history; it now waits, and fails if none arrives. And
the reproduction job checks trace *tables* from committed per-service results; repeating the
step from the raw traces needs the 27 GB download and is not automated.

One CI failure was found while preparing this release: apply mode had changed memory before CPU
was decided. It was a real flaw, not a flaky test, and is defect 10 in the audit.

## 10. Deployment and reproduction

```bash
make reproduce    # every synthetic experiment and table, compared with the published ones: 1 minute
make kind-e2e     # cluster, Prometheus, demo workloads, optimizer, tests: about 20 minutes
```

```bash
helm install cost-optimizer oci://ghcr.io/anishc23/charts/k8s-cost-optimizer --version 0.3.0 \
  --namespace cost-optimizer --create-namespace \
  --set prometheus.address=http://prometheus.monitoring.svc.cluster.local:9090
```

The [release](https://github.com/anishc23/kubernetes-cost-engine/releases/tag/v0.3.0) carries a
signed image for amd64 and arm64 with SBOM and provenance, the chart, and the CLI for Linux and
macOS with checksums. Checked after publishing, without credentials: the image and chart can be
pulled, the image runs and reports commit `96f5aa9`, its signature belongs to this repository's
release workflow, and the macOS CLI and the chart match their checksums.

From the raw traces: `make traces-fetch traces` (27 GB). Requirements and caveats:
[reproducibility.md](research/reproducibility.md).

## 11. Remaining limitations

- Not used in production and not reviewed by anyone outside the project.
- Two traces, from 2011 and 2018, long-lived services only, neither from Kubernetes.
- The current CPU default was chosen on half of the services of the traces it was tested on. A
  third trace would be a stronger test.
- The CPU criterion ignores latency. For latency-sensitive services on busy nodes the default
  margin is too small.
- The latency experiment used one synthetic service on one laptop, three runs per condition.
- 10,000 workloads were tested against a stand-in, and real Prometheus with 100 workloads.
  Never both together.

## 12. Future research

1. A CPU criterion based on latency, from queueing theory or measurement.
2. Reacting within minutes through in-place resizing, since history does not predict change.
3. A recent Kubernetes trace that links OOM kills to containers, which would close the memory
   interval.
4. The revised default on a third trace.

## 13. Verified achievements for a CV

- Evaluated Kubernetes right-sizing on 49,800 simulated conditions and 6,704 production services
  from Google and Alibaba traces, with hypotheses committed in advance.
- Showed that at equal reliability the observed maximum reserves less capacity than percentiles.
- Replaced a default that had passed simulation, cutting held-out failures from 12.8% to 4.1%
  (Alibaba) and 4.4% to 2.0% (Google).
- Measured that prompt responses on a contended node took about twice the average CPU demand.
- Built and released the service in Go, with signed multi-arch images, tested end to end on two
  Kubernetes versions.
- Reduced memory retained between cycles from 662 MB to about 3 MB at 1,000 workloads, and
  benchmarked 10,000.

**Not to be claimed:** production use, money saved, a novel algorithm, superiority over VPA, or
latency improved for real users.

## 14. Presenting it to academic supervisors

Ten minutes, one idea: *how would you know that a resource recommendation was good?*

1. **The problem** (2 min). Usage is censored by the configuration you are judging. Show the two
   definitions in [problem_statement.md](research/problem_statement.md).
2. **The method** (2 min). Known demand in simulation, intervals on traces, hypotheses first.
3. **The result** (3 min). Figure 15: same reliability, very different price. Explain why.
4. **What went wrong** (2 min). A default that passed simulation and failed on real services.
   Then figure 17: capacity is not latency.
5. **What you would do next** (1 min). Section 12, and ask what they would do.

Expect: *"Isn't usage at the limit exactly what you cannot evaluate?"* (Yes, hence 0.6% to
38.5%.) *"You chose the new default on the same traces."* (Different services, same traces; a
real limitation.) *"What is new compared with Autopilot?"* (Not the recommender. The
evaluation, and that anyone can repeat it.) Send
[external_validation.md](research/external_validation.md) and [live.md](research/live.md)
beforehand.

## 15. Presenting it to industry

Start with an incident, not the study: *the tool that prevents OOM kills would have been
OOM-killed itself.*

1. **What it does** (1 min), with the diagram in the README.
2. **A bug hunt** (3 min). The 662 MB snapshot, or replicas summed: how it was found, why the
   tests had missed it, what stops it from returning.
3. **A decision you can defend** (3 min). Why no informers, queue or leader election: the
   measurements in [performance.md](docs/performance.md).
4. **Safe change** (2 min). Opt-in, bounded steps, dry run, optimistic concurrency, cooldown
   stored on the object, and the CI failure that improved it.
5. **What you would not promise** (1 min). Reserved capacity is not money.

Preparation: [interview-guide.md](docs/interview-guide.md).

---

## A. CV descriptions

**ETH Zurich, EPFL: research**

> **Kubernetes Cost Optimization Engine**, independent project, 2026. Go, Python.
> Studied how to evaluate resource recommendations when the usage data is censored by the
> configuration under test. Combined simulation with known demand (49,800 conditions), 6,704
> services from Google and Alibaba traces under hypotheses fixed in advance, and a controlled
> latency experiment on Kubernetes. Found that at equal reliability the observed maximum reserves
> less than percentiles, that a policy validated in simulation failed for up to 13% of production
> services, and that covering CPU demand does not keep responses fast. All results reproduce with
> one command.

**Goldman Sachs, BlackRock: engineering**

> **Kubernetes Cost Optimization Engine**, independent project, 2026. Go, Kubernetes, Prometheus,
> Helm.
> Built a service that recommends, and optionally applies, container resource requests: client-go,
> PromQL, REST API, CLI, signed multi-arch releases, end-to-end tests on two Kubernetes versions.
> Writes are opt-in, bounded, dry-run first and use optimistic concurrency. Found a leak keeping
> 662 MB alive between cycles and cut it to 3 MB; benchmarked cycles of 10,000 workloads at 182 MB
> peak heap. Selected policies on one half of 6,704 production services and reported on the other.

**European MSc applications**

> **Kubernetes Cost Optimization Engine**, independent project, 2026. Go, Python, Kubernetes.
> Designed, built and evaluated a system that sizes container resources from usage history.
> Compared statistical methods, including the Kubernetes Vertical Pod Autoscaler's, on 49,800
> simulated conditions and 6,704 services from public Google and Alibaba traces, using confidence
> intervals, held-out evaluation and hypotheses fixed in advance. Results contradicted the
> project's own design twice and are reported as such. Open source, documented and reproducible.

## B. GitHub presentation

- **Description** (set): "Right-sizes Kubernetes CPU and memory requests, and tests whether such
  advice can be trusted: 49,800 simulated conditions and 6,704 production services from Google and
  Alibaba traces."
- **Topics** (set): 15, among them `kubernetes`, `rightsizing`, `prometheus`, `systems-research`
  and `reproducible-research`. Recommended change: remove `distributed-systems`, which promises
  more than the project contains (see C).
- **README:** question, findings, architecture, demo, quick start, limits. The first screen
  states the problem and links the explorer.
- **Release:** v0.3.0, marked latest. Pin the repository on your profile.

## C. Readiness

Out of 10, for an independent student project. A self-assessment, not an expert's review.

| | Rating | Why |
|---|---:|---|
| Research maturity | 7 | Clear question, hypotheses fixed first, negative results reported. Old traces, no outside review, and a default selected on the traces it was tested on |
| Systems engineering | 8 | Measured, tested on real clusters, defects documented. Never operated for real users |
| Distributed systems depth | 4 | A single process by design. Bounded concurrency, idempotent and conditional writes and failure recovery are there; replication, consensus and partitioning are not. Do not present it as a distributed systems project |
| Cloud infrastructure | 8 | Kubernetes, Prometheus, Helm, RBAC, supply chain. One local cluster type, no managed cloud |
| Reproducibility | 9 | One command, checked in CI on another processor. The latency experiment and the raw traces need more effort |
| Academic presentation | 7 | Complete report, protocols and a documented literature search. Markdown rather than a paper, and unreviewed |
| Industry interview readiness | 6 to 9 | The material is there. The number depends on you: explain sections 5, 6 and 9 without notes first |

This project can support an application. It cannot secure an internship, a publication or a
place on a programme.
