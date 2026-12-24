"""Analysis of the live experiment (research/live_protocol.md).

Reads experiments/results/live/ and writes tables live_latency and live_hypotheses and
figure 17.
"""

from __future__ import annotations

import numpy as np
import pandas as pd

import common

LIVE = common.RESULTS_DIR / "live"
ORDER = ["steady, idle node", "steady, contended", "bursty, contended"]


def summarise(d: pd.DataFrame) -> pd.DataFrame:
    """Median, lowest and highest of the repetitions. Three runs support a range, not
    a confidence interval."""
    rows = []
    for (c, r), g in d.groupby(["condition", "ratio"]):
        row = {"condition": c, "ratio": r, "runs": len(g), "request_milli": int(g.request_milli.iloc[0])}
        for k in ("p50_ms", "p99_ms", "within_100ms", "cpu_milli"):
            row |= {k: g[k].median(), f"{k}_min": g[k].min(), f"{k}_max": g[k].max()}
        rows.append(row)
    t = pd.DataFrame(rows)
    t["condition"] = pd.Categorical(t["condition"], ORDER, ordered=True)
    return t.sort_values(["condition", "ratio"])


def verdicts(t: pd.DataFrame, m: pd.DataFrame) -> pd.DataFrame:
    at = lambda c, r: t[(t.condition == c) & (t.ratio == r)].iloc[0]
    contended = [at("steady, contended", r) for r in (0.5, 0.8)]
    off = max(abs(x.cpu_milli / x.request_milli - 1) for x in contended)
    idle = at("steady, idle node", 0.5).p99_ms / at("steady, idle node", 2.0).p99_ms
    steady, bursty = at("steady, contended", 1.1).within_100ms, at("bursty, contended", 1.1).within_100ms
    enough = lambda c: next((f"x{r:g}" for r in sorted(t.ratio.unique()) if at(c, r).within_100ms >= 0.99), "none tested")
    low, high = m[m.level <= 0.9], m[m.level >= 1.1]
    exact = (low.killed == low.containers).all() and (high.killed == 0).all()
    return pd.DataFrame([
        ("L1", off <= 0.15, "; ".join(f"request {x.request_milli:.0f}m, obtained {x.cpu_milli:.0f}m" for x in contended)),
        ("L2", idle <= 1.5, f"p99 at x0.5 is {idle:.2f} times that at x2.0"),
        ("L3", steady >= 0.99, f"{100 * steady:.1f}% within 100 ms at x1.1; 99% first reached at {enough('steady, contended')}"),
        ("L4", bursty < 0.99, f"{100 * bursty:.1f}% within 100 ms at x1.1; 99% first reached at {enough('bursty, contended')}"),
        ("L5", exact, "killed: " + ", ".join(f"{r.killed}/{r.containers} at x{r.level:g}" for r in m.itertuples())),
    ], columns=["hypothesis", "supported", "evidence"])


def figure(t: pd.DataFrame):
    plt = common.setup_matplotlib()
    fig, axes = plt.subplots(1, 3, figsize=(11, 3.4))
    colors = dict(zip(ORDER, ("#666666", common.COLOR_NEUTRAL, common.COLOR_RISK)))
    for ax, key, title in ((axes[0], "cpu_milli", "CPU obtained (m)"), (axes[1], "p99_ms", "p99 latency (ms, log)"), (axes[2], "within_100ms", "answered within 100 ms (%)")):
        k = 100 if key == "within_100ms" else 1
        for c in ORDER:
            g = t[t.condition == c]
            ax.plot(g.ratio, k * g[key], "o-", color=colors[c], lw=1.8, ms=5, label=c)
            ax.vlines(g.ratio, k * g[f"{key}_min"], k * g[f"{key}_max"], color=colors[c], lw=1.2)
        ax.set_title(title)
        ax.set_xlabel("request / demand")
    r = np.array(sorted(t.ratio.unique()))
    axes[0].plot(r, r * 400, color="black", lw=0.8, ls=":", label="the request itself")
    axes[0].set_ylim(0, 620)
    axes[1].set_yscale("log")
    handles, labels = axes[0].get_legend_handles_labels()
    fig.legend(handles, labels, loc="lower center", ncol=4, bbox_to_anchor=(0.5, -0.09))
    fig.tight_layout()
    common.save(fig, "fig17_live", """
The live experiment: an HTTP server needing 400m of CPU, with its request varied. Points
are medians of three runs, bars their range. On a contended node the server gets its
request and no more, and latency needs more headroom than throughput does.""")


def main(quiet=False):
    d, m = pd.read_csv(LIVE / "latency.csv"), pd.read_csv(LIVE / "memory.csv")
    t = summarise(d)
    common.write_table(t.set_index("condition"), "live_latency")
    v = verdicts(t, m)
    common.write_table(v.set_index("hypothesis"), "live_hypotheses")
    figure(t)
    if quiet:
        return
    print(t[["condition", "ratio", "cpu_milli", "p50_ms", "p99_ms", "within_100ms"]].round(3).to_string(index=False))
    for r in v.itertuples():
        print(r.hypothesis, "supported" if r.supported else "REFUTED", "-", r.evidence)


if __name__ == "__main__":
    main()
