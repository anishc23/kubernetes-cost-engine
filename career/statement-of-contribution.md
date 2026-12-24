# Statement of Contribution

*What was built and found, how it was made, and what was borrowed, written so that each claim
can be checked.*

---

## How this project was made

I initiated and directed this project, and I am responsible for what it claims. It was
developed with substantial AI assistance: the code, the detailed design, the analysis and the
documentation were largely produced with an AI coding assistant, working from my
specifications and requests.

**What I set:**

- the research question: do different policies for CPU and memory save cost without
  unacceptable risk, and how would one know;
- the frame of the study: a baseline system, competing strategies, workload classes with
  known ground truth, reliability measured next to savings, and ablations;
- the requirement that evidence of OOM kills must prevent unsafe memory reductions;
- the rule that results contradicting the design are reported;
- the second phase: validation on production traces, an audit of the code against its
  documentation, and the engineering standards for release;
- the scope, and when to stop.

**What was worked out with AI assistance, within that frame:** the implementation and tests,
the calibration of the workload classes, the treatment of censored usage, the constrained
objective, the protocols, the statistical analysis, the diagnosis of defects, and the text.

No code was taken from another right-sizing implementation. The Vertical Pod Autoscaler's
algorithm was reimplemented as a baseline and is checked against the upstream module.

## The parts that matter most

**The evaluation methodology.** Observed usage is censored by the configuration under test.
The evaluation separates demand from observation, censors the observation deliberately, and
scores recommendations against demand over a period the engine never saw.

**The workload classes.** Ten generative classes whose peaks fall in three regimes relative to
p95 and p99. A first version put every peak within reach of p99, which would have made the
comparison uninformative. The corrected properties are asserted by tests.

**The constrained objective.** A feasibility constraint instead of a weighted score, because a
weighted score needs an exchange rate between dollars and OOM kills that nobody can defend.

**The separation of strategies and safety gates.** Strategies compute from statistics only;
gates may hold a reduction back. This keeps the experimental baselines honest.

## What was found

The evidence is in `research/results.md`, `research/external_validation.md` and
`research/live.md`. The most valuable findings:

1. A reliability constraint *reverses* the ranking of strategies, so evaluating savings alone
   gives the wrong order, not merely an optimistic one.
2. At equal reliability, the observed maximum reserves less than any percentile, on
   production traces from Google and Alibaba.
3. The observed maximum is still not an upper bound: with no margin it survived 47% of
   conditions in simulation.
4. Covering the CPU work does not keep responses fast on a busy node.

## What went wrong, and was corrected

**The default policy, twice.** CPU p95 × 1.15 left 34% of demanded work unserved on bursty
workloads. Its replacement passed in simulation and was too small for 5% and 13% of
production services. The current default was chosen on half of those services and tested on
the other half.

**The production path.** Usage was summed over replicas and compared with a per-pod request,
and apply mode was documented but never connected. Both were found by checking the code
against its documentation ([audit](../docs/audit.md)).

**An ablation that measured nothing.** The OOM-protection ablation gave identical results with
the gate on and off, because no workload in the catalogue ever ran out of memory. A
configuration with under-provisioned workloads was added, and both versions are reported.

**A safety invariant that was too strong.** "No gate may lower a recommendation" failed when a
gate rightly cancelled a small increase. The invariant is now `result ≥ min(proposed, current)`.

**A CLI that silently ignored flags** placed after an argument. Found by using it against a
real cluster, not by a test.

## What was borrowed

**Ideas, with attribution** (see `research/related_work.md`):

- Percentile-based right-sizing with asymmetric handling of CPU and memory is the Kubernetes
  Vertical Pod Autoscaler's design.
- The recommendation-only operating model is Goldilocks' contribution.
- That per-workload right-sizing is only half the problem, and bin packing the other half,
  comes from the cluster scheduling literature.
- Conformal prediction has been applied to right-sizing virtual machines before.

**Libraries:** client-go, the Prometheus Go client, sigs.k8s.io/yaml; pandas, numpy and
matplotlib for analysis.

## What the evidence supports

> On controlled synthetic workloads with known demand, and on long-lived services from two
> production clusters, these right-sizing strategies behave in these measurable ways, and the
> differences between them are large enough to matter operationally.

Not supported: results from a live production cluster, superiority over existing tools, or a
novel algorithm.
