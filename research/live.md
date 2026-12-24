# Live experiment

Every other result in this project defines failure on resources. This experiment measured
what a CPU request means for someone waiting for a response, on a real Kubernetes 1.37 node
whose two CPUs were shared with a neighbour that wanted all of them. It follows a
[protocol](live_protocol.md) fixed beforehand. It is a laboratory test on one laptop, not a
production deployment.

![Latency and CPU against the request](../analysis/figures/fig17_live.png)

## Results

The server needs 5 ms of CPU per request and receives 80 requests per second: 400m nominally,
445m measured with the cost of HTTP. The table shows medians of three runs of 20 s.

| Request / nominal demand | Idle node: within 100 ms | Contended, steady | Contended, bursty | p99, contended, steady |
|---:|---:|---:|---:|---:|
| 0.5 | 100% | 0% | 1% | 10 s (timeout) |
| 1.0 | 100% | 0% | 11% | 6.0 s |
| 1.1 | 100% | 4% | 8% | 3.2 s |
| 1.25 | 100% | 65% | 21% | 466 ms |
| 1.5 | 100% | 72% | 40% | 354 ms |
| 2.0 | 100% | 99.4% | 68% | 96 ms |

**L1, a contended container gets its request and no more: refuted.** With a request of 320m
it obtained 325m to 382m under steady load, close to the 347m its weight entitles it to. With 200m it
obtained anywhere from 193m to 494m, against 213m. The direction is as assumed, the
precision is not.

**L2, without contention the request does not matter: supported.** Even at half the demand,
p99 stayed at 14 ms. A request is a share, and on an idle node there is nobody to share with.

**L3, a margin of 1.1 is enough for steady load: refuted,** and clearly. Four percent of
requests finished in time. Relative to the *measured* demand, 1.1 is no margin at all; but at
1.25, which is 12% above it and so comparable to the shipped default, it was still only 65%.
Reaching 99% took 2.0, or 1.8 times the measured demand.

**L4, bursts need more: supported.** With the same average load arriving in bursts, no tested
request reached 99%. Even 2.0 gave 68%.

**L5, a container is killed exactly when its limit is below its working set: supported.** All
45 containers with limits up to 0.95 of the working set were killed, one of 15 at 1.0, and
none of 45 above.

## What this changes

**The CPU criterion of this project measures capacity, not responsiveness.** A request that
leaves under 1% of CPU work unserved can still make users wait, because work that is served
late counts as served. Queues grow long well before capacity runs out. On a fully contended
node, the failure rates in the [external validation](external_validation.md) are therefore
*too optimistic* for services with latency goals.

**On a node with spare capacity they are too pessimistic,** since the request then has no
effect at all. Which of the two applies depends on the node, which neither the traces nor the
engine know.

**The ranking of methods is not affected in an obvious way.** They are compared at the same
criterion. But the comparison says which method reserves the least for a given capacity risk,
and nothing about latency.

**In practice:** for a service with latency goals on busy nodes, size CPU at about twice its
average demand, or more if load comes in bursts, or scale on latency instead. The shipped
default suits work that can wait. Memory needs no such caution: the model is accurate, and
the default margin of 1.25 is on the safe side of a sharp edge.

**A defect came to light.** The kubelet labelled 3 of the 46 kills "Error" instead of
"OOMKilled". The engine relied on the label, so it would have overlooked them and might have
gone on to reduce the memory of a container that was being killed. It now treats every
SIGKILL as a possible memory kill.

## Reliability of these numbers

- The experiment was run twice. The first attempt was discarded for faulty instruments, after
  its summary had been seen ([protocol](live_protocol.md)). On latency, the two agree: 13%
  against 4% in time at 1.1, 69% against 65% at 1.25, 98% against 99% at 2.0.
- Three runs per condition support a range, not a confidence interval. At 1.5, the runs ranged
  from 56% to 95%.
- The memory part ran once more with ten containers per level because the first attempt had
  stopped at the unlabelled kill; both sets are included.
- The neighbour never rests, which is the worst case. Real nodes lie in between.
- One synthetic service, one machine, arm64, a virtual machine under macOS. The shape should
  carry over. The numbers should not be quoted for other systems.

Reproduce with `make live-experiment` (Docker, about 35 minutes). Data:
`experiments/results/live/`.
