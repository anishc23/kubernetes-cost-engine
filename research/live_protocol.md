# Live experiment: protocol

Committed before the experiment was run.

Everything so far defines failure on resources: a request was too small if usage exceeded
it. This experiment asks what that means for someone waiting for a response, on a real
Kubernetes node with a real kernel scheduler. It is a controlled laboratory test on one
machine, not a production deployment.

## What is tested

The replay model behind all CPU results assumes that on a fully contended node a container
gets about its request. The memory results assume that a container is killed exactly when
its working set exceeds its limit.

## Set-up

- A two-node kind cluster. The worker is pinned to 2 CPUs and runs only the subject and a
  neighbour. The load generator runs on the other node.
- **Subject:** an HTTP server. Each request burns 5 ms of CPU, measured on its own thread's
  clock, so the demand is known whatever the contention. No CPU limit.
- **Load:** open loop, Poisson arrivals, 80 per second on average: 400m of demand. Open
  loop means that a slow server does not slow the arrivals.
  - *steady:* constant rate.
  - *bursty:* the same average, with 1 s bursts at 3× the base rate every 5 s.
- **Neighbour:** burns all CPU it can get. Its request fills the rest of the node, so that
  requests add up to the node's 2 CPUs. Absent in the uncontended condition.
- **Request / demand:** 0.5, 0.8, 1.0, 1.1, 1.25, 1.5, 2.0, changed by in-place resize, so
  the process is not restarted.
- 20 s per condition after 3 s of warm-up, 3 repetitions in random order, for steady
  contended, bursty contended and steady uncontended.

**Memory:** containers that touch 200 MiB and hold it, with limits at 0.8 to 1.25 times
the working set measured in an unconstrained run; 5 containers per level.

**Pilot.** A pilot of six 4-second runs came first, to check the machinery. It showed that
limiting the worker by quota creates no competition for cores, so pinning replaced it.

**Second attempt.** The full experiment was run twice. The first attempt is kept as
`latency_first_attempt.csv` and was discarded for two faults in the instruments. Its summary
had been looked at by then, so the second attempt was not blind. CPU use was requested from the server under test, which could not
answer when overloaded. And nothing confirmed that a resize had reached the kernel. In the
second attempt CPU comes from the kernel's accounting of the pod, and each run starts only
once the kernel shows the weight that belongs to the request. Conditions, order, measures
and hypotheses are unchanged.

## Measures

Median and 99th percentile latency from the scheduled arrival time; share of requests
answered within 100 ms; CPU obtained by the subject. For memory: containers killed.

## Hypotheses

| | Hypothesis | Refuted if |
|---|---|---|
| L1 | Under contention the subject gets its request and no more | at ratios 0.5 and 0.8, where it wants more, CPU obtained is not within 15% of the request |
| L2 | Without contention the request does not matter | p99 at ratio 0.5 is over 1.5 times that at 2.0 |
| L3 | The project's CPU default is enough for steady load: at ratio 1.1 users notice little | at 1.1, under contention, fewer than 99% of requests finish within 100 ms |
| L4 | Load with the same average but bursts needs more | bursty load at 1.1 meets the 99% mark as well |
| L5 | A container is killed exactly when its limit is below its working set | any survives at 0.9 or below, or any is killed at 1.1 or above |
