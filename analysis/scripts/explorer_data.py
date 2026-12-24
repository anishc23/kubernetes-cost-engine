"""Build site/data.json, the data behind the interactive explorer.

Everything in the explorer comes from the committed result files, reduced to what
the page needs. Nothing is typed in by hand.
"""

from __future__ import annotations

import json
import pathlib

import numpy as np
import pandas as pd

import common
import traces

OUT = pathlib.Path(__file__).resolve().parents[2] / "site" / "data.json"
GRID = [round(1 + 0.05 * i, 2) for i in range(41)]  # margins 1.00 to 3.00
R = lambda v: None if v is None or not np.isfinite(v) else round(float(v), 4)


TITLES = {
    "H1": "a reliability constraint reverses the strategy ranking",
    "H2": "a margin cannot rescue a statistic that misses the event",
    "H3": "the observed maximum is not an upper bound",
    "H4": "burstiness above 20 marks where p99 × 1.25 fails",
    "H5": "the default at the time is reliable",
    "H6": "CPU and memory fail on different containers",
    "H7": "longer history is more reliable",
    "H8a": "a calibrated margin holds for other services",
    "H8b": "a calibrated margin holds later in time",
    "H8c": "a calibrated margin does not transfer between clusters",
    "H9": "VPA saves more and fails more than the default",
    "H10": "summing over replicas oversizes requests",
}


def synthetic() -> dict:
    """Per class, statistic and margin: median saving and the share of runs that
    met the constraint, one resource at a time."""
    d = common.load("main")
    d = d[d["cpu_strategy"] != "current"]
    out = {"margins": [1.0, 1.15, 1.25, 1.5], "classes": list(d["workload_class"].cat.categories), "cpu": {}, "memory": {}}
    cpu = d.drop_duplicates(["workload_class", "seed", "cpu_strategy", "cpu_safety_factor"])
    m = common.load("main")
    m = m[m["memory_strategy"] != "current"]
    mem = m.drop_duplicates(["workload_class", "seed", "memory_strategy", "memory_safety_factor"])
    for res, t, strat, sf, rec, dec, ok in (
        ("cpu", cpu, "cpu_strategy", "cpu_safety_factor", "recommended_cpu_milli", "declared_cpu_milli", cpu["cpu_throttle_fraction"] <= 0.01),
        ("memory", mem, "memory_strategy", "memory_safety_factor", "recommended_memory_bytes", "declared_memory_bytes", mem["oom_kills"] == 0),
    ):
        t = t.assign(saving=1 - t[rec] / t[dec], ok=ok)
        for (c, s, f), g in t.groupby(["workload_class", strat, sf], observed=True):
            out[res].setdefault(s, {}).setdefault(c, []).append([R(g["saving"].median()), R(g["ok"].mean())])
    return out


def trace(ds: str) -> dict:
    df = traces.load(ds)
    out = {"label": traces.LABEL[ds]}
    for res in ("cpu", "memory"):
        d = traces.pick(df, res)
        curves = {}
        for base in traces.BASES:
            rows = [traces.score(d, d[base] * m) for m in GRID]
            curves[base] = [[R(r[k]) for k in ("saving", "fail_lo", "fail_hi", "wilson_lo", "wilson_hi")] for r in rows]
        refs = {}
        for name, r in (("Shipped default", d["revised"]), ("VPA", d["vpa"]), ("Perfect forecast", d["need"])):
            s = traces.score(d, r)
            refs[name] = [R(s["saving"]), R(s["fail_lo"]), R(s["fail_hi"])]
        out[res] = {"containers": len(d), "curves": curves, "references": refs}
    return out


def ablations() -> list[dict]:
    """Each component switched off, on exactly the conditions both runs share."""
    keys = ["workload_class", "seed", "cpu_strategy", "memory_strategy", "cpu_safety_factor", "memory_safety_factor", "observation_window_hours"]
    rows = []
    for label, on, off in (("All safety gates", "main", "ablation_no_gates"),
                           ("OOM protection, on workloads already being killed", "oom_recovery", "oom_recovery_no_gate")):
        a, b = common.load(on), common.load(off)
        for df in (a, b):
            for c in keys[:1] + keys[2:4]:
                df[c] = df[c].astype(str)
        m = a.merge(b, on=keys, suffixes=("_on", "_off"))
        for state in ("on", "off"):
            rows.append({"component": label, "state": state, "n": len(m), "saving": R(m[f"savings_fraction_{state}"].median()),
                         "feasible": R(m[f"feasible_{state}"].mean()), "kills": R(m[f"oom_kills_{state}"].mean())})
    return rows


def drift() -> list[dict]:
    d = traces.drift()
    d = d[~d.policy.str.contains("sweep") & (d.policy != "conformal")]
    return [{"dataset": r.dataset, "resource": r.resource, "policy": r.policy, "fail": R(r.fail_lo), "reserved": R(r.reserved), "changes": R(r.change_rate)}
            for r in d.itertuples()]


def main():
    hyp = pd.read_csv(common.TABLES_DIR / "trace_hypotheses.csv")
    data = {
        "margins": GRID,
        "traces": {ds: trace(ds) for ds in traces.DATASETS},
        "synthetic": synthetic(),
        "equal": [{"dataset": r.dataset, "resource": r.resource, "base": r.base, "margin": R(r.margin), "saving": R(r.saving), "fail": R(r.fail_lo)}
                  for r in pd.read_csv(common.TABLES_DIR / "trace_equal_reliability.csv").itertuples()],
        "ablations": ablations(),
        "drift": drift(),
        "titles": TITLES,
        "hypotheses": hyp.to_dict("records"),
    }
    OUT.write_text(json.dumps(data, separators=(",", ":")) + "\n")
    print(f"{OUT.name}: {OUT.stat().st_size / 1024:.0f} KB")


if __name__ == "__main__":
    main()
