# Scalability

How far the current design goes, on what evidence, and what would have to change
beyond that. Measurements are in [performance.md](performance.md).

## What limits it

| Resource | Growth | At 10,000 single-container workloads |
|---|---|---|
| Prometheus queries | 3 per container per cycle | 30,000 per cycle |
| Optimizer time | linear, about 1.4 s per 1,000 workloads | 14.5 s per cycle (measured) |
| Optimizer memory | concurrency × one workload's series, plus about 3 KB per result | 182 MB peak, 28 MB between cycles (measured) |
| Kubernetes API | 4 or 5 list calls per namespace per cycle | independent of workload count |

Prometheus is the constraint. At the measured 350 to 660 queries/s, 30,000 queries
take **about a minute** of a 15-minute cycle on a 4-CPU server that has nothing
else to do.

The optimizer's own path has been run with 10,000 workloads, against a stand-in that
answers instantly. The minute of Prometheus time is extrapolated from a server holding 100
workloads. End to end on a cluster, it has been run with a handful.

## What to change first, and when

1. **Lengthen the interval.** Recommendations move over days. Going from 15 minutes
   to an hour cuts load by four and needs no code.
2. **Ask for fewer points.** A 5-minute step returns a fifth of the data, and
   transfer dominates query cost. The price is smoothing: the
   [trace study](../research/external_validation.md) measures how much risk hides
   inside a 5-minute step.
3. **Recording rules**, for a further factor of two on CPU queries.
4. **Shard by namespace.** `kubernetes.namespaces` already restricts an instance to
   a subset, so several instances can divide a cluster. What is missing is a
   combined summary.

## Considered and not built

**Informers instead of lists.** Discovery lists pods and controllers once per
cycle. An informer would replace that with a watch and a permanently resident copy
of every pod in the cluster. That pays off for controllers that react within
seconds. This one looks every 15 minutes, so it would exchange a few list calls for
constant memory and a harder failure mode.

**Leader election.** Two replicas in recommendation-only mode would duplicate every
query to no benefit. In apply mode they would each spend their own per-cycle
budget, so the chart refuses `apply` with more than one replica. If the pod dies,
Kubernetes restarts it; the cost is one missed cycle of advice.

**Queues and workers.** A cycle is one process fanning out over a bounded pool.
There is no work to hand over that outlives the cycle, and repeating a cycle is
always safe, so there is nothing for a broker or a dead-letter queue to protect.

**A database.** Everything except the last snapshot can be recomputed from
Prometheus. The one fact that must survive a restart, when a workload was last
changed, is stored on the workload itself.

## Behaviour under pressure

| Condition | What happens |
|---|---|
| Prometheus answers 429 or 5xx, or refuses connections | up to 3 attempts per query, exponential backoff with full jitter |
| A query times out | not retried: repeating a query the server could not afford makes it worse |
| Every workload fails | the previous snapshot is kept and its age is exported |
| Some workloads fail | the rest are published and the failures listed |
| A cycle outlasts the interval | ticks are dropped, so cycles never overlap |
| Another writer edits a workload mid-cycle | the patch is rejected by its `resourceVersion` and retried next cycle |
