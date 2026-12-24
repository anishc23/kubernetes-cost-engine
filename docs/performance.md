# Performance

All figures were measured on an Apple M5 (10 cores, 16 GB) with Go 1.27.5 in
December 2026. Absolute values will differ elsewhere. Every number here can be
regenerated:

```bash
make bench              # micro-benchmarks and the full-cycle benchmark
make bench-prometheus   # real Prometheus; needs Docker, about 2 minutes
```

## Where a cycle spends its time

An analysis cycle discovers workloads, issues three range queries per container
(CPU, memory, throttling), computes a recommendation and prices it. With 7 days of
one-minute samples, each query returns 10,080 points.

`BenchmarkCycle` runs that whole path over HTTP against a stand-in that answers
instantly, so it measures the optimizer's own cost:

| Workloads | Queries | Time | Peak heap | Kept afterwards | GC pauses |
|---:|---:|---:|---:|---:|---:|
| 10 | 30 | 20 ms | | 0.9 MB | |
| 100 | 300 | 145 ms | | 1.4 MB | |
| 1,000 | 3,000 | 1.3 s | 43 MB | 3 MB | 63 ms |
| 10,000 | 30,000 | 14.5 s | 182 MB | 28 MB | 114 ms |

Time grows linearly. At 10,000 workloads the peak heap is about a third of the chart's
512Mi limit. Pauses are totals for the cycle, spread over hundreds of collections.

Profiling the 1,000-workload case:

- Decoding Prometheus' JSON is the largest identifiable cost, at about 37% of CPU
  time. Response bodies and decoded samples account for most allocation.
- The recommendation itself takes about 0.25 ms per container, or 0.25 s of the
  cycle's total CPU time.

The engine's arithmetic is not worth optimising further. Asking for fewer points
would be.

### The memory figure was once 662 MB

The snapshot served by the API used to hold a reference to every raw series until
the next cycle, 15 minutes later. Nothing read them. At 1,000 workloads that kept
**662 MB** alive, more than the chart's own 512Mi limit: a tool meant to prevent
OOM kills would have been killed at roughly 800 workloads. Attaching the series to
a private copy of each workload reduced it to 2 to 3 MB.
`TestSnapshotDoesNotRetainUsageSeries` keeps it that way.

## API latency

From a snapshot in memory, measured at the handler (`BenchmarkAPI`):

| Request | 100 workloads | 10,000 workloads |
|---|---:|---:|
| `/summary` | 4 µs | 4 µs |
| `/recommendations/{ns}/{name}` | 7 µs | 42 µs |
| `/recommendations`, all of them | 0.4 ms | 36 ms, 87 MB allocated |

The full listing is the one expensive request. Clients of large clusters should filter;
`limit` shortens the response but not the work.

## Kubernetes API requests

One request for the list of namespaces and four per namespace (pods, Deployments,
StatefulSets, CronJobs; a fifth with DaemonSets), whatever the number of workloads.
`TestDiscoveryRequestCount` checks it. The client is limited to 50 requests per second with
bursts of 100. Lists are not paginated, so a namespace with very many pods means one
large response.

## What Prometheus can serve

`scripts/bench-prometheus.sh` backfills a real Prometheus (v2.54.1, limited to 4
CPUs) with 7 days of data for 100 workloads of 3 pods, and issues the production
queries:

| Query | Concurrency | p50 | p99 | Queries/s |
|---|---:|---:|---:|---:|
| CPU: `max(sum by (pod) (rate(...)))` | 1 | 9.1 ms | 14.6 ms | 107 |
| | 8 | 17.6 ms | 64 ms | 351 |
| | 32 | 91.3 ms | 276 ms | 287 |
| Memory: `max(...)` | 1 | 5.7 ms | 6.8 ms | 172 |
| | 8 | 10.7 ms | 33.5 ms | 659 |
| | 32 | 42.2 ms | 159 ms | 611 |
| CPU from a recording rule | 1 | 4.5 ms | 5.6 ms | 217 |
| | 8 | 9.0 ms | 21.3 ms | 824 |
| | 32 | 35.2 ms | 90.4 ms | 781 |

Two conclusions:

- **The default concurrency of 8 is right for a server this size.** Raising it to
  32 lowers throughput and multiplies latency by about five.
- **Recording rules are worth about a factor of two on the CPU query**, not the
  order of magnitude an earlier version of the architecture document assumed. A
  recorded series still returns 10,080 points, and moving those points is most of
  the cost.

Limits of this benchmark: client and server share a machine, so there is no
network; the server holds only this data; and its cache is warm after the first
pass over the workloads. A busy production Prometheus will be slower.

## Micro-benchmarks

| Operation | Time |
|---|---:|
| Recommendation for one container, 7 days at 1 min | 0.25 ms |
| Recommendation for one container, 1 day at 1 min | 0.04 ms |
| Four percentiles from one sort, 7 days | 0.17 to 0.22 ms |
| The same four computed separately | 0.70 to 0.83 ms |
| Packing 20,000 pods onto nodes | 36 ms |
