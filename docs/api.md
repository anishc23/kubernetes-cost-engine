# API reference

Read-only HTTP, JSON, port 8080. No authentication: see [security.md](security.md) before
exposing it. Responses come from the last completed analysis, so they are fast and may be
up to one `analysis.interval` old; every one carries `generated_at`. All are sent with
`Cache-Control: no-store`.

| Endpoint | Returns |
|---|---|
| `GET /api/v1/summary` | Totals: reserved cost before and after, whole nodes before and after, decisions by type |
| `GET /api/v1/recommendations` | Recommendations, largest saving first |
| `GET /api/v1/recommendations/{namespace}/{workload}` | One workload; 404 if it was not analysed |
| `GET /api/v1/workloads` | What was discovered: declared resources, restarts, OOM kills, throttling |
| `GET /api/v1/policy` | The policy in force and its ID; calibrated margins if enabled |
| `GET /api/v1/version` | Build information |
| `GET /healthz` | 200 while the process runs, whatever the state of its dependencies |
| `GET /readyz` | 200 once dependencies answer and one analysis has completed, else 503 with the reason |

Metrics are served separately, on port 9090 at `/metrics`.

## Filters on `/recommendations`

| Parameter | Meaning |
|---|---|
| `namespace` | Exact match |
| `decision` | `DECREASE`, `INCREASE`, `NO_CHANGE`, `BLOCKED` or `INSUFFICIENT_DATA`, for either resource |
| `risk` | `LOW`, `MODERATE`, `HIGH` or `UNKNOWN`, for either resource |
| `min_savings_usd` | Only workloads saving at least this much a month. Workloads that need more have negative savings |
| `limit` | At most this many; `total_matching` still counts all |

An unparseable number gives 400 with `{"error": "..."}`. `/workloads` accepts `namespace`.

## A recommendation

```json
{
  "namespace": "prod", "name": "checkout", "kind": "Deployment", "replicas": 3,
  "policy_id": "a1890b8c77be",
  "containers": [{
    "container": "app",
    "cpu": {
      "decision": "DECREASE", "risk": "LOW",
      "current": "2000m", "recommended": "1380m", "savings_fraction": 0.31,
      "reason": "decrease CPU request from 2000m to 1380m based on max of observed usage x 1.10 safety factor ...",
      "observed": { "mean": "180m", "p95": "340m", "p99": "410m", "max": "1250m", "burstiness": 6.9 },
      "strategy": "max", "safety_factor": 1.1, "samples": 10080, "window_hours": 168
    },
    "memory": { "decision": "BLOCKED", "risk": "HIGH", "gates": ["oom-protection"], "...": "..." }
  }],
  "cost": { "monthly_savings_usd": 45.62, "...": "..." }
}
```

- `recommended` is absent when the decision is `INSUFFICIENT_DATA`: the engine makes no
  claim, which is not the same as recommending no change.
- `BLOCKED` means a safety gate withheld a reduction; `gates` names it and `reason`
  explains it.
- `policy_id` is a hash of the whole policy. Two recommendations with the same ID were
  made under identical rules.

## Stability

Fields may be added under `/api/v1`. Removing or redefining one would need `/api/v2`.
