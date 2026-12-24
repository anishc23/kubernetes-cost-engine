# Resume bullets

Three framings of the same work. Every number is measured and has a source in the table
at the end. [project-status.pdf](project-status.pdf) has the same facts with repository
status; `make status` regenerates it.

## Research
*research internships, MSc applications, systems groups*

> **Kubernetes Cost Optimization Engine** — Go, Python, Kubernetes, Prometheus
>
> - Designed an evaluation of Kubernetes right-sizing that accounts for usage data being
>   censored by the configuration under test: known demand in simulation (49,800
>   conditions), failure-rate intervals on production traces.
> - Tested pre-registered hypotheses on 6,704 services from Google and Alibaba cluster
>   traces (1.4 billion rows); two of five simulation findings examined did not transfer.
> - Showed that at an equal 5% failure rate the observed maximum reserves less capacity
>   than any percentile, for CPU and memory on both traces.
> - Measured on a real, contended Kubernetes node that covering the CPU work is not enough
>   for prompt responses, which took about twice the average demand.
> - Refuted the project's own default policy, which was 100% reliable in simulation but
>   too small for 13% of Alibaba services; its replacement failed for 4.1% of held-out
>   services.
> - Applied split conformal prediction to calibrate safety margins and measured where its
>   guarantee breaks: under drift over time and transfer between clusters.

**Short:**

> Evaluated Kubernetes right-sizing on 49,800 simulated conditions and 6,704 production
> services from Google and Alibaba traces with pre-registered hypotheses; showed that at
> equal reliability the observed maximum is cheaper than any percentile, and replaced the
> project's own default accordingly.

## Systems, cloud, SRE
*infrastructure, platform and cloud engineering*

> **Kubernetes Cost Optimization Engine** — Go, Kubernetes, Prometheus, Helm
>
> - Built a Kubernetes right-sizing service in Go with client-go and the Prometheus API:
>   REST API, CLI, Helm chart, Grafana dashboard, signed multi-arch image with SBOM.
> - Implemented opt-in cluster writes with bounded step size, per-cycle budget, cooldown,
>   server-side dry run and optimistic concurrency; verified on a real API server in CI.
> - Cut memory retained between cycles from 662 MB to about 3 MB at 1,000 workloads by
>   finding that snapshots kept raw samples alive; benchmarked cycles of 10,000.
> - Benchmarked the production queries against a real Prometheus, which showed that
>   recording rules give 2x rather than the assumed order of magnitude.
> - Audited the code against its documentation and fixed eleven defects, including one that
>   sized N-replica workloads at N times their need.

**Short:**

> Built a Go service that right-sizes Kubernetes workloads from Prometheus history, with
> bounded opt-in writes, least-privilege RBAC and signed releases; tested end to end on
> kind and benchmarked at 10,000 workloads.

## Finance and enterprise platforms
*quantitative infrastructure, large-scale platform roles*

> **Kubernetes Cost Optimization Engine** — Go, Python
>
> - Framed capacity reduction as minimising cost under an explicit reliability
>   constraint, and quantified the trade-off on 6,704 production services.
> - Built out-of-sample validation into model choice: policies are selected on one half
>   of the services and reported on the other.
> - Calibrated safety margins with a distribution-free method and measured how far its
>   guarantee degrades under drift.
> - Separated freed capacity from actual savings with a node-packing estimate that reports
>   zero when no machine is freed.

## Sources

| Claim | Where |
|---|---|
| 49,800 conditions | `experiments/results/*.csv.gz`, ten configurations |
| 6,704 services, 1.4 billion rows | `experiments/results/traces/*.provenance.json` |
| Maximum cheapest at equal reliability | `analysis/tables/trace_equal_reliability.csv` |
| 13% and 4.1% | `analysis/tables/trace_revision.csv`, `trace_strategies.csv` |
| Two of five findings did not transfer | README table; H1, H3, H4, H6, H7 in `research/external_validation.md` |
| Twice the average demand | `research/live.md`; one synthetic service on one machine |
| 662 MB to 3 MB, 10,000 workloads, 2x from recording rules | `docs/performance.md` |
| Eleven defects | `docs/audit.md` |

**Do not claim:** savings in money, results from a live production cluster, a novel
algorithm, that conformal right-sizing is new, or that this is better than VPA. The
repository contradicts each of these, and an interviewer may read it.
