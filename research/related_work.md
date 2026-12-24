# Related work

What already exists, and what this project adds to it. Bibliographic details were
checked against Crossref and arXiv in December 2026. Statements about papers marked † rest
on their abstracts.

## Vertical scaling in production

**Autopilot** (Rzadca et al., EuroSys 2020) [1] is the closest published work and
the most important comparison. It sets CPU and memory limits for Borg jobs from
usage history and states the same tension this project studies: reduce slack
without causing throttling or OOM kills. Google reports a slack of 23% for
autopiloted jobs against 46% for manually managed ones, and ten times fewer jobs
severely affected by OOMs.†

Autopilot was measured in deployment, which is stronger evidence than anything
here. What an outside reader cannot do is repeat it: the workloads, the
implementation and the outcomes are Google's. This project asks a smaller question
that anyone can check.

**Kubernetes Vertical Pod Autoscaler** [2] implements the same family of ideas in
the open: a decaying histogram per container, the 90th percentile of CPU samples
and of daily memory peaks, and a 15% margin. Treating CPU and memory differently
is VPA's design, not this project's. VPA also does what this project does not:
continuous operation, eviction-aware updates and in-place resizing. Its target
algorithm is reimplemented here as a baseline and checked against the upstream
code.

**Goldilocks** [3] presents VPA's recommendations in a dashboard, so results for
VPA's target apply to it.

**Kubecost and OpenCost** solve cost allocation, a different and harder problem
that needs billing data. No comparison is made with them.

## Sizing from history

**SHOWAR** (Baarzi and Kesidis, SoCC 2021) [22]† sets the CPU and memory of microservices
from the variance of past usage. A rule in that spirit, the mean plus three standard
deviations, is included as a baseline. At equal reliability it cost more than the observed
maximum in all four cases ([table](../analysis/tables/trace_equal_reliability.csv)). This
tests the sizing rule on services, not SHOWAR as a system.

**RUBAS** (Rattihalli et al., IEEE CLOUD 2019) [23]† estimates container resources on
Kubernetes and applies them by migrating containers instead of restarting them, with VPA as
the comparison; earlier work by the same author [24]† does so on Mesos. **HAPPIES** (CCGrid
2024) [25]† and **Coach** (ASPLOS 2025) [26]† predict demand from history to overcommit
whole machines, Coach by combining VMs that peak at different times. That is information a
per-container recommender does not use. **Golgi** (Li et al., SoCC 2023)
[28]† overcommits serverless functions from their past usage and watches for the
consequences. **Shekhar et al.** (IEEE CLOUD 2018) [27]† show why
interference between neighbours belongs in the decision, which the
[live experiment](live.md) confirms.

## Recent work close to this project

Two 2026 preprints overlap with parts of this repository, and it would be wrong to
present those parts as new.

- **Majd, Cheng and Pahlevan** [4]† apply conformal prediction to right-sizing
  virtual machines, using it to form prediction intervals around learned forecasts
  of utilisation. Conformal right-sizing is therefore not a contribution of this
  project. The use here is narrower: no forecasting model, only a calibrated
  margin on a statistic operators already use, together with a test of whether its
  guarantee survives time and a change of cluster.
- **Karakaya, Şengül and Kaplan** [5]† build a Kubernetes operator that puts
  recommendations through layered safety checks, including a memory-leak gate this
  project lacks. Its savings are projections; how often the resulting requests
  would have been too small is not reported in the abstract.

## Evaluating against an oracle

**Bashir et al.** (EuroSys 2021) [6]† study machine-level overcommitment by
asking what a policy with perfect knowledge of future usage would do, and measure
practical policies against that "peak oracle" on the Google trace. The held-out
need used here is the same idea at the level of one container's request.

**Resource Central** (Cortez et al., SOSP 2017) [7] shows that VM behaviour in
Azure is predictable from history and uses the predictions in resource management.

**Cohen et al.** (SIGMETRICS 2017) [17]† formulate overcommitment as bin packing with
chance constraints: capacity may be exceeded, but only with a stated probability. The
target failure rate used here is the same idea applied to one request at a time, estimated
from data rather than from an assumed distribution.

**Kumbhare et al.** (USENIX ATC) [18]† use predictions of workload behaviour to
oversubscribe power, and **Ambati et al.** (OSDI 2020) [19] lend out unused VM capacity
while protecting its owner. Both accept that estimates fail and design for it, which the
[drift study](drift.md) suggests is necessary here as well.

## Learned forecasts

**Christofidi, Papaioannou and Doudali** (SoCC 2023) [29]† ask whether machine learning is
necessary for forecasting cloud resource usage. Their LSTM models scored well, and on
inspection were returning the previous value shifted by one step. This project's
[drift study](drift.md) meets the same wall from another side: what matters is the change,
and past usage does not announce it.

## Online control

**FIRM** (Qiu et al., OSDI 2020) [20]† manages fine-grained resources for microservices from
live telemetry and learned models, against latency objectives. **ElasticDocker**
(Al-Dhuraibi et al., IEEE CLOUD 2017) [21] resizes containers while they run. Such systems
react within seconds and need no forecast. A request set from history, as studied here, is
the slower outer loop.

## Traces

**Reiss et al.** (SoCC 2012) [8] characterise the 2011 Google trace, including the
gap between requested and used resources that motivates right-sizing. **Tirmazi et
al.** (EuroSys 2020) [9] revisit Borg with a 2019 trace. **Guo et al.** (IWQoS
2019) [10] analyse the Alibaba trace used here. They find that memory is the
bottleneck and that over 90% of the latency-critical applications are written in
Java.† That matters for reading the results: a Java heap tends to fill the memory
it is given, so its usage says little about its need. **Luo et al.** (SoCC 2021)
[11] describe Alibaba's microservices.

## Methods borrowed

Split conformal prediction comes from Vovk, Gammerman and Shafer [12]; Angelopoulos
and Bates [13] give an accessible account. **Barber et al.** [14] analyse what
happens when exchangeability fails, which is the situation of any system that
calibrates on the past. **Gibbs and Candès** [15] adapt the target online under
distribution shift, a natural next step.

Reporting an interval of possible failure rates when usage is censored, instead of
assuming a value for what cannot be seen, follows the partial identification
approach of **Manski** [16].

## What this project adds

1. **An evaluation that takes censoring seriously.** Usage capped by a limit is not
   demand. In simulation the true demand is generated, so recommendations can be
   scored against it. On traces it is unknown, so failure rates are bounded rather
   than guessed. No published evaluation of VPA's targets on public production
   traces was found in a [documented search](literature/README.md).
2. **A transfer study.** The same hypotheses tested on synthetic workloads and on
   two production traces, with the rejection rules fixed beforehand.
3. **A test of calibrated margins where their assumption fails:** forward in time,
   and from one cluster to another.
4. **An open harness.** Another recommender can be put through the same evaluation.

Not claimed: a new algorithm, an improvement on Autopilot or VPA in operation, or
results from a live production cluster.

## References

1. K. Rzadca et al. *Autopilot: workload autoscaling at Google.* EuroSys 2020. doi:10.1145/3342195.3387524
2. Kubernetes Autoscaler project, Vertical Pod Autoscaler v1.8.1. https://github.com/kubernetes/autoscaler
3. Fairwinds. *Goldilocks.* https://github.com/FairwindsOps/goldilocks
4. M. Majd, F. Cheng, A. Pahlevan. *Right-sizing Recommendations (RSR): Cloud Workload Conformal Prediction for Virtual Machines in Data Center Operations.* arXiv:2607.24773, 2026 (preprint).
5. A. Karakaya, E. Şengül, A. Kaplan. *Safety-Gated Autoscaling: A Multi-Layered Defense Architecture for Kubernetes Vertical Resource Optimization.* arXiv:2607.26503, 2026 (preprint).
6. N. Bashir et al. *Take it to the limit: peak prediction-driven resource overcommitment in datacenters.* EuroSys 2021. doi:10.1145/3447786.3456259
7. E. Cortez et al. *Resource Central: Understanding and Predicting Workloads for Improved Resource Management in Large Cloud Platforms.* SOSP 2017. doi:10.1145/3132747.3132772
8. C. Reiss et al. *Heterogeneity and dynamicity of clouds at scale: Google trace analysis.* SoCC 2012. doi:10.1145/2391229.2391236
9. M. Tirmazi et al. *Borg: the next generation.* EuroSys 2020. doi:10.1145/3342195.3387517
10. J. Guo et al. *Who limits the resource efficiency of my datacenter: an analysis of Alibaba datacenter traces.* IWQoS 2019. doi:10.1145/3326285.3329074
11. S. Luo et al. *Characterizing microservice dependency and performance: Alibaba trace analysis.* SoCC 2021. doi:10.1145/3472883.3487003
12. V. Vovk, A. Gammerman, G. Shafer. *Algorithmic Learning in a Random World.* 2nd ed., Springer 2022. doi:10.1007/978-3-031-06649-8
13. A. N. Angelopoulos, S. Bates. *Conformal Prediction: A Gentle Introduction.* Foundations and Trends in Machine Learning, 2023. doi:10.1561/2200000101
14. R. F. Barber, E. J. Candès, A. Ramdas, R. J. Tibshirani. *Conformal prediction beyond exchangeability.* Annals of Statistics, 2023. doi:10.1214/23-aos2276
15. I. Gibbs, E. Candès. *Adaptive Conformal Inference Under Distribution Shift.* arXiv:2106.00170, 2021.
16. C. F. Manski. *Partial Identification of Probability Distributions.* Springer 2003. doi:10.1007/b97478
17. M. C. Cohen, P. W. Keller, V. Mirrokni, M. Zadimoghaddam. *Overcommitment in Cloud Services: Bin Packing with Chance Constraints.* SIGMETRICS 2017. doi:10.1145/3078505.3078530
18. A. Kumbhare et al. *Prediction-Based Power Oversubscription in Cloud Platforms.* USENIX ATC. arXiv:2010.15388
19. P. Ambati et al. *Providing SLOs for Resource-Harvesting VMs in Cloud Platforms.* OSDI 2020.
20. H. Qiu et al. *FIRM: An Intelligent Fine-Grained Resource Management Framework for SLO-Oriented Microservices.* OSDI 2020. arXiv:2008.08509
21. Y. Al-Dhuraibi, F. Paraiso, N. Djarallah, P. Merle. *Autonomic Vertical Elasticity of Docker Containers with ElasticDocker.* IEEE CLOUD 2017. doi:10.1109/CLOUD.2017.67

22. A. F. Baarzi, G. Kesidis. *SHOWAR: Right-Sizing And Efficient Scheduling of Microservices.* SoCC 2021. doi:10.1145/3472883.3486999
23. G. Rattihalli, M. Govindaraju, H. Lu, D. Tiwari. *Exploring Potential for Non-Disruptive Vertical Auto Scaling and Resource Estimation in Kubernetes.* IEEE CLOUD 2019. doi:10.1109/CLOUD.2019.00018
24. G. Rattihalli. *Exploring Potential for Resource Request Right-Sizing via Estimation and Container Migration in Apache Mesos.* UCC Companion 2018. doi:10.1109/UCC-Companion.2018.00035
25. Z. Huang et al. *HAPPIES: a History-Aware Efficient Cloud Resource Overcommitment System.* CCGrid 2024. doi:10.1109/CCGrid59990.2024.00064
26. B. Reidys et al. *Coach: Exploiting Temporal Patterns for All-Resource Oversubscription in Cloud Platforms.* ASPLOS 2025. doi:10.1145/3669940.3707226
27. S. Shekhar et al. *Performance Interference-Aware Vertical Elasticity for Cloud-Hosted Latency-Sensitive Applications.* IEEE CLOUD 2018. doi:10.1109/CLOUD.2018.00018
28. S. Li et al. *Golgi: Performance-Aware, Resource-Efficient Function Scheduling for Serverless Computing.* SoCC 2023. doi:10.1145/3620678.3624645
29. G. Christofidi, K. Papaioannou, T. D. Doudali. *Is Machine Learning Necessary for Cloud Resource Usage Forecasting?* SoCC 2023. doi:10.1145/3620678.3624790

How the search was done, with all candidates and decisions, is in
[literature/](literature/README.md).
