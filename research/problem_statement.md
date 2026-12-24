# Problem statement

Kubernetes reserves capacity by declared request. Engineers declare generously
because the penalties are lopsided: too large wastes money quietly, too small
throttles or kills the workload. Right-sizing tools propose smaller requests from
past usage.

**The problem studied here is how to tell whether such a proposal is good.** The
obvious check, comparing it with observed usage, fails where it matters most:

- CPU a container wanted but was denied is not recorded as used.
- Memory a container needed beyond its limit is not recorded either. The container
  is killed at the limit.

So usage data is *right-censored by the configuration being judged*, and most
strongly when that configuration is too tight.

## Formal version

A container has demand $d_t$ and a request $r$. Under a cap $c$, monitoring records
$u_t = \min(d_t, c)$. From $u$ on a fitting window $F$, a method chooses $r$, which
is then used over a later window $H$. It is feasible if

$$\frac{\sum_{t\in H}\max(0, d_t - r)}{\sum_{t\in H} d_t} \le \varepsilon \quad\text{(CPU)}, \qquad \max_{t\in H} d_t \le r \quad\text{(memory)}.$$

The aim is to minimise total reserved capacity subject to a bound on how often
requests are infeasible. The constraint stays separate from the objective: no
exchange rate between dollars and OOM kills is assumed.

Write $\eta$ for the smallest feasible request on $H$. If $u$ never reaches $c$ on
$H$, then $\eta$ is known. If it does, only $\eta \ge \max_H u$ is known, and whether
a request at or above $c$ would have sufficed cannot be determined.

This is a statement about capacity. It does not say how long anyone waits: work served late
is still served. The [live experiment](live.md) measures that difference.

## Two ways to get an answer

| | Demand | What a failure rate means |
|---|---|---|
| Simulation ([methodology](methodology.md)) | generated, so known exactly | exact, for workloads someone designed |
| Production traces ([external validation](external_validation.md)) | observed only up to the cap | an interval, for workloads nobody designed |

Neither suffices alone. The project uses the first to understand mechanisms and the
second to find out which of them matter.
