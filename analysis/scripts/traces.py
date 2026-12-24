"""Analysis of the external-validation study on production traces.

Reads experiments/results/traces/ and writes the tables, the verdict on each
pre-registered hypothesis, and figures 12-16. The design is fixed by
research/external_validation_protocol.md; anything beyond it is marked
exploratory here and in the report.

Every request is a fraction of the declared request. A method is a rule that
turns fitted statistics into such a fraction, and it fails on a container when the
held-out period needed more. Where usage was pressed against its cap the need is
unknown, so failure rates are intervals: certain failures up to certain failures
plus unresolved cases.
"""

from __future__ import annotations

import json
import sys

import numpy as np
import pandas as pd

import common

TRACES = common.RESULTS_DIR / "traces"
DATASETS = ["google-2011", "alibaba-2018"]
LABEL = {"google-2011": "Google 2011", "alibaba-2018": "Alibaba 2018"}
BASES = ["mean", "p50", "p90", "p95", "p99", "max"]
MARGINS = [1.0, 1.15, 1.25, 1.5, 2.0]
FLOOR = 0.01
# Results carry four significant digits; a shortfall below that is not evidence.
TOLERANCE = 1.001
GATE = 20.0


def load(name: str) -> pd.DataFrame:
    df = pd.read_csv(TRACES / f"{name}.csv.gz", dtype={"id": str, "group": str})
    cpu = df["resource"] == "cpu"
    df["primary"] = cpu == (df["fit_on"] == "mean")
    df["need"] = np.where(cpu, df["need_mean"], df["need_peak"])
    # The rule used by SHOWAR (SoCC 2021), which sizes from the mean and variance.
    df["mean+3sd"] = df["mean"] + 3 * df["stddev"]
    df["burstiness"] = df["max"] / df["mean"].where(df["mean"] > 0)
    return df


def pick(df, resource, episode="main"):
    return df[df["primary"] & (df["resource"] == resource) & (df["episode"] == episode)]


def score(d: pd.DataFrame, request, need: str = "need") -> dict:
    """Outcome of deploying `request` (a fraction per container)."""
    r = np.maximum(np.asarray(request, dtype=float), FLOOR)
    fail = d[need].to_numpy() > r * TOLERANCE
    unresolved = ~fail & (d["eval_censored"].to_numpy() == 1)
    saving = 1 - r
    w = d["request"].to_numpy()
    n = len(d)
    return {
        "n": n,
        "saving": float(np.sum(saving * w) / np.sum(w)),
        "saving_median": float(np.median(saving)),
        "fail_lo": float(fail.mean()), "fail_hi": float((fail | unresolved).mean()),
        "wilson_lo": common.wilson(int(fail.sum()), n)[0],
        "wilson_hi": common.wilson(int((fail | unresolved).sum()), n)[1],
        # Requests removed from containers that then coped, over all requests.
        # An infeasible reduction earns nothing, as in the original study.
        "feasible_saving": float(np.sum(np.where(fail, 0, saving) * w) / np.sum(w)),
    }


def bootstrap(d, request, key, need="need", n=1000, seed=7):
    rng = np.random.default_rng(seed)
    r = pd.Series(np.asarray(request, dtype=float), index=d.index)
    out = []
    for _ in range(n):
        i = rng.integers(0, len(d), len(d))
        out.append(score(d.iloc[i], r.iloc[i], need)[key])
    return float(np.quantile(out, 0.025)), float(np.quantile(out, 0.975))


def conformal(scores: np.ndarray, alpha: float) -> float:
    """Independent implementation of calibrate.Margin, checked against it below."""
    s = np.sort(np.asarray(scores, dtype=float))
    k = int(np.ceil((len(s) + 1) * (1 - alpha) - 1e-9))
    return float("inf") if len(s) == 0 or k > len(s) else float(s[max(k, 1) - 1])


def needed_margin(d: pd.DataFrame, base: str) -> np.ndarray:
    need, stat = d["need"].to_numpy(), d[base].to_numpy()
    with np.errstate(divide="ignore", invalid="ignore"):
        return np.where(need <= FLOOR, 0.0, np.where(stat > 0, need / stat, np.inf))


def gated(d, base="p99", margin=1.25, gate=GATE):
    """base x margin, with reductions withheld above the burstiness gate."""
    r = d[base] * margin
    return np.where((d["burstiness"] > gate) & (r < 1), 1.0, r)


# --- tables -------------------------------------------------------------------

def strategies(data) -> pd.DataFrame:
    rows = []
    for ds, df in data.items():
        for res in ("cpu", "memory"):
            d = pick(df, res)
            methods = [(b, m, d[b] * m) for b in BASES for m in MARGINS]
            methods += [("shipped default", np.nan, d["default"]), ("revised default", np.nan, d["revised"]), ("VPA", np.nan, d["vpa"]), ("mean + 3 sd", np.nan, d["mean+3sd"]),
                        ("no change", np.nan, np.ones(len(d))), ("oracle", np.nan, d["need"])]
            for name, m, r in methods:
                row = {"dataset": ds, "resource": res, "method": name, "margin": m, **score(d, r)}
                if np.isnan(m) and name not in ("no change", "oracle"):
                    row["saving_low"], row["saving_high"] = bootstrap(d, r, "saving")
                rows.append(row)
    return pd.DataFrame(rows)


def coverage(data) -> pd.DataFrame:
    """Failure rates of conformal margins in and out of their calibration setting."""
    rows = []
    for ds, df in data.items():
        other = next(d for d in data if d != ds)
        go = {(m["resource"], m["base"], m["alpha"], m["episode"], m["half"]): m["margin"]
              for m in json.loads((TRACES / f"{ds}.margins.json").read_text())}
        for res, base in (("cpu", "p99"), ("memory", "max")):
            main, prior = pick(df, res), pick(df, res, "prior")
            test = main[main["half"] == 1]
            for alpha in (0.01, 0.05, 0.10):
                sources = {
                    "other services, same period": (main[main["half"] == 0], test),
                    "same services, earlier period": (prior, main),
                    "other dataset": (pick(data[other], res), main),
                }
                for name, (cal, tst) in sources.items():
                    m = conformal(needed_margin(cal, base), alpha)
                    if name != "other dataset":
                        key = (res, base, alpha, "main" if "same period" in name else "prior", 0 if "same period" in name else -1)
                        ref = go[key]
                        assert ref is not None and abs(ref - m) <= 0.005 * ref + 1e-3, (key, ref, m)
                    rows.append({"dataset": ds, "resource": res, "base": base, "alpha": alpha,
                                 "calibrated_on": name, "n_cal": len(cal), "margin": m, **score(tst, tst[base] * m)})
    return pd.DataFrame(rows)


def windows(data) -> pd.DataFrame:
    rows = []
    for ds, df in data.items():
        for res in ("cpu", "memory"):
            for ep in df["episode"].unique():
                d = pick(df, res, ep)
                kind, _, size = ep.partition("-")
                if ep in ("main", "prior"):
                    kind, size = ("window", "4d") if ep == "main" else ("prior", "4d")
                rows.append({"dataset": ds, "resource": res, "kind": kind, "size": size, **score(d, d["default"])})
    t = pd.DataFrame(rows)
    t["hours"] = t["size"].map(lambda s: int(s[:-1]) * (24 if s[-1] == "d" else 1))
    return t.sort_values(["dataset", "resource", "kind", "hours"]).drop_duplicates(["dataset", "resource", "kind", "size"])


def hidden_peaks(data) -> pd.DataFrame:
    """Score the same requests on the peaks inside each step instead of its mean."""
    rows = []
    for ds, df in data.items():
        for res in ("cpu", "memory"):
            for fit_on in ("mean", "peak"):
                d = df[(df["resource"] == res) & (df["episode"] == "main") & (df["fit_on"] == fit_on)]
                for need in ("need_mean", "need_peak"):
                    rows.append({"dataset": ds, "resource": res, "fitted_on": fit_on, "judged_on": need[5:],
                                 **score(d, d["default"], need)})
    return pd.DataFrame(rows)


def replicas() -> pd.DataFrame:
    rows = []
    for ds in DATASETS:
        r = pd.read_csv(TRACES / f"{ds}.replicas.csv.gz")
        for res in ("cpu", "memory"):
            d = r[r["resource"] == res]
            for how in ("sum", "envelope", "pooled", "average"):
                req = np.maximum(d[how] * 1.25, FLOOR)
                fail = d["need"] > req * TOLERANCE
                rows.append({"dataset": ds, "resource": res, "aggregate": how, "groups": len(d),
                             "median_oversizing": float((req / d["need"].clip(lower=FLOOR)).median()),
                             "saving": float(np.sum((1 - req) * d["request"]) / d["request"].sum()),
                             "fail": float(fail.mean())})
    return pd.DataFrame(rows)


# --- exploratory: decided after seeing the results above ------------------------

def equal_reliability(data) -> pd.DataFrame:
    """What each statistic costs once its margin is set to the same failure rate.

    The margin is calibrated on half 0 of the services and judged on half 1."""
    rows = []
    for ds, df in data.items():
        for res in ("cpu", "memory"):
            d = pick(df, res)
            cal, tst = d[d["half"] == 0], d[d["half"] == 1]
            for base in [*BASES, "mean+3sd"]:
                m = conformal(needed_margin(cal, base), 0.05)
                r = tst[base] * m
                lo, hi = bootstrap(tst, r, "saving")
                rows.append({"dataset": ds, "resource": res, "base": base, "margin": m, **score(tst, r), "saving_low": lo, "saving_high": hi})
    return pd.DataFrame(rows)


def revision(data) -> pd.DataFrame:
    """The default chosen on half 0, judged on half 1, beside the one it replaced."""
    rows = []
    for ds, df in data.items():
        d = pick(df, "cpu")
        for half in (0, 1):
            q = d[d["half"] == half]
            for name in ("default", "revised", "vpa"):
                rows.append({"dataset": ds, "half": "chosen on" if half == 0 else "held out", "policy": name, **score(q, q[name])})
    return pd.DataFrame(rows)


def random_splits(data, n=500) -> pd.DataFrame:
    """Average failure rate over many calibration/test splits. The guarantee is
    about this average; a single split scatters around it."""
    rows = []
    rng = np.random.default_rng(0)
    for ds, df in data.items():
        for res, base in (("cpu", "p99"), ("memory", "max")):
            need = needed_margin(pick(df, res), base)
            for alpha in (0.05, 0.10):
                f = []
                for _ in range(n):
                    p = rng.permutation(len(need))
                    cal, tst = p[: len(p) // 2], p[len(p) // 2:]
                    f.append(float((need[tst] > conformal(need[cal], alpha) * TOLERANCE).mean()))
                rows.append({"dataset": ds, "resource": res, "alpha": alpha, "mean_failure": np.mean(f), "sd": np.std(f)})
    return pd.DataFrame(rows)


def failure_causes(data) -> pd.DataFrame:
    """How often a failure needed more than anything in the fitted history."""
    rows = []
    for ds, df in data.items():
        for res, base in (("cpu", "p99"), ("memory", "max")):
            d = pick(df, res)
            fail = d["need"] > np.maximum(d[base] * 1.25, FLOOR) * TOLERANCE
            unseen = d["need"] > d["max"] * TOLERANCE
            rows.append({"dataset": ds, "resource": res, "failures": int(fail.sum()), "share_beyond_history": float(unseen[fail].mean()),
                         "share_below_gate": float((d["burstiness"][fail] <= GATE).mean()),
                         "fit_censored": float(d["fit_censored"].mean()), "eval_censored": float(d["eval_censored"].mean())})
    return pd.DataFrame(rows)


def provisioning(data) -> pd.DataFrame:
    """How far requests miss the need: headroom where they suffice, shortfall where
    they do not. Services whose need is unknown are left out."""
    rows = []
    for ds, df in data.items():
        for res in ("cpu", "memory"):
            d = pick(df, res)
            d = d[(d["eval_censored"] == 0) & (d["need"] > FLOOR)]
            for name, r in (("declared", np.ones(len(d))), ("revised default", d["revised"]), ("p95 x1.15", d["p95"] * 1.15), ("mean x1.15", d["mean"] * 1.15), ("VPA", d["vpa"])):
                ratio = np.maximum(np.asarray(r, dtype=float), FLOOR) / d["need"].to_numpy()
                over, under = ratio[ratio * TOLERANCE >= 1], ratio[ratio * TOLERANCE < 1]
                rows.append({"dataset": ds, "resource": res, "policy": name, "n": len(d), "over_median": float(np.median(over)),
                             "over_p90": float(np.quantile(over, 0.9)), "under_share": len(under) / len(d),
                             "under_median": float(np.median(under)) if len(under) else np.nan})
    return pd.DataFrame(rows)


def drift() -> pd.DataFrame:
    return pd.concat([pd.read_csv(TRACES / f"{ds}.drift.csv.gz") for ds in DATASETS], ignore_index=True)


def drift_verdicts(d) -> pd.DataFrame:
    """Decision rules D1-D4 of research/drift_protocol.md."""
    out = []
    for (ds, res), g in d.groupby(["dataset", "resource"], sort=False):
        p = g[g.policy != "daily, margin sweep"].set_index("policy")
        sweep = g[g.policy == "daily, margin sweep"]
        ratio = p.loc["daily"].fail_lo / p.loc["static"].fail_lo
        s = p.loc["shift-aware"]
        better = sweep[(sweep.fail_lo <= s.fail_lo) & (sweep.reserved <= s.reserved)]
        a = p.loc["adaptive conformal"].fail_lo
        c = p.loc["daily"].change_rate
        for h, ok, why in (
            ("D1", ratio <= 0.5, f"daily fails on {100 * p.loc['daily'].fail_lo:.1f}% of service-days, static on {100 * p.loc['static'].fail_lo:.1f}%"),
            ("D2", better.empty, "no fixed margin matches it" if better.empty else f"daily x{better.margin.iloc[0]:.2f} fails and reserves no more"),
            ("D3", 0.04 <= a <= 0.06, f"fails on {100 * a:.1f}%; without adaptation {100 * p.loc['conformal'].fail_lo:.1f}%"),
            ("D4", c <= 0.10, f"requests change on {100 * c:.1f}% of service-days"),
        ):
            out.append({"hypothesis": h, "dataset": ds, "resource": res, "supported": bool(ok), "evidence": why})
    return pd.DataFrame(out)


def packing() -> pd.DataFrame:
    rows = []
    for ds in DATASETS:
        p = json.loads((TRACES / f"{ds}.packing.json").read_text())
        for r in p:
            rows.append({"dataset": ds, **r, "capacity_freed": 1 - (r["cpu"] + r["memory"]) / 2, "machines_freed": 1 - r["machines"] / p[0]["machines"]})
    return pd.DataFrame(rows)


# --- hypotheses -----------------------------------------------------------------

def verdicts(data, strat, cov, win, rep) -> list[dict]:
    out = []

    def add(h, ds, res, supported, evidence):
        out.append({"hypothesis": h, "dataset": ds, "resource": res, "supported": bool(supported), "evidence": evidence})

    def row(ds, res, method, margin=None):
        q = strat[(strat.dataset == ds) & (strat.resource == res) & (strat.method == method)]
        return (q if margin is None else q[np.isclose(q["margin"], margin)]).iloc[0]

    pct = lambda v: f"{100 * v:.1f}%"
    rng = lambda r: pct(r.fail_lo) if r.fail_hi - r.fail_lo < 5e-4 else f"{pct(r.fail_lo)} to {pct(r.fail_hi)}"
    for ds, df in data.items():
        for res in ("cpu", "memory"):
            at = strat[(strat.dataset == ds) & (strat.resource == res) & np.isclose(strat["margin"], 1.15)]
            a, b = at.loc[at.saving.idxmax()], at.loc[at.feasible_saving.idxmax()]
            add("H1", ds, res, a.method != b.method,
                f"most saving: {a.method} ({pct(a.saving)}, fails {rng(a)}); most feasible saving: {b.method} ({pct(b.feasible_saving)})")
        p, m = row(ds, "memory", "p95", 2.0), row(ds, "memory", "max", 1.25)
        add("H2", ds, "memory", p.fail_lo > m.fail_lo, f"p95 x2.0 fails {rng(p)}; max x1.25 fails {rng(m)}")
        m1 = row(ds, "memory", "max", 1.0)
        add("H3", ds, "memory", m1.fail_lo > 0.05, f"max x1.0 fails {rng(m1)}")

        d = pick(df, "cpu")
        plain, gate = score(d, d["p99"] * 1.25), score(d, gated(d))
        removed = 1 - gate["fail_lo"] / plain["fail_lo"] if plain["fail_lo"] else float("nan")
        add("H4", ds, "cpu", removed >= 0.5,
            f"gate at {GATE:.0f} removes {pct(removed)} of the failures of p99 x1.25 "
            f"({pct(plain['fail_lo'])} to {pct(gate['fail_lo'])}); it blocks {pct((d['burstiness'] > GATE).mean())} of containers")
        for res in ("cpu", "memory"):
            s = row(ds, res, "shipped default")
            add("H5", ds, res, s.fail_hi <= 0.05, f"fails {rng(s)}; saves {pct(s.saving)}")

        c, m = pick(df, "cpu").set_index("id"), pick(df, "memory").set_index("id")
        j = c.join(m, rsuffix="_m", how="inner")
        fc, fm = j["need"] > np.maximum(j["p95"] * 1.15, FLOOR) * TOLERANCE, j["need_m"] > np.maximum(j["p95_m"] * 1.15, FLOOR) * TOLERANCE
        both, expected = (fc & fm).mean(), fc.mean() * fm.mean()
        lift = both / expected if expected else float("nan")
        add("H6", ds, "both", not lift > 2, f"both fail on {pct(both)} against {pct(expected)} expected under independence ({lift:.2f}x)")

        for res in ("cpu", "memory"):
            w = win[(win.dataset == ds) & (win.resource == res) & (win.kind == "window")].set_index("size")
            add("H7", ds, res, w.loc["4d"].fail_lo < w.loc["6h"].fail_lo,
                f"default fails {rng(w.loc['6h'])} on 6 h of history, {rng(w.loc['4d'])} on 4 days")
            v, s = row(ds, res, "VPA"), row(ds, res, "shipped default")
            add("H9", ds, res, v.saving > s.saving and v.fail_lo > s.fail_lo,
                f"VPA saves {pct(v.saving)}, fails {rng(v)}; default saves {pct(s.saving)}, fails {rng(s)}")
        for h, name in (("H8a", "other services, same period"), ("H8b", "same services, earlier period"), ("H8c", "other dataset")):
            for res in ("cpu", "memory"):
                q = cov[(cov.dataset == ds) & (cov.resource == res) & (cov.calibrated_on == name) & cov.alpha.isin([0.05, 0.10])]
                holds = bool((q.wilson_lo <= q.alpha).all())
                add(h, ds, res, holds if h != "H8c" else not holds,
                    "; ".join(f"target {pct(r.alpha)}: fails {rng(r)} at margin {r.margin:.2f}" for r in q.itertuples()))
        for res in ("cpu", "memory"):
            q = rep[(rep.dataset == ds) & (rep.resource == res)].set_index("aggregate")
            add("H10", ds, res, q.loc["sum"].median_oversizing > q.loc["envelope"].median_oversizing and q.loc["envelope"].fail <= q.loc["pooled"].fail,
                f"median request / need: sum {q.loc['sum'].median_oversizing:.2f}x, envelope {q.loc['envelope'].median_oversizing:.2f}x, "
                f"pooled {q.loc['pooled'].median_oversizing:.2f}x; failures {pct(q.loc['sum'].fail)}, {pct(q.loc['envelope'].fail)}, {pct(q.loc['pooled'].fail)}")
    return out


# --- figures ----------------------------------------------------------------------

HIGHLIGHT = {"cpu": "max", "memory": "max"}
MUTED = "#b9bec4"


def fig_tradeoff(plt, data):
    grid = np.round(np.arange(1.0, 3.001, 0.05), 2)
    fig, axes = plt.subplots(2, 2, figsize=(9, 7), sharey="row")
    for i, res in enumerate(("cpu", "memory")):
        for j, (ds, df) in enumerate(data.items()):
            ax, d = axes[i, j], pick(df, res)
            for base in BASES:
                pts = [score(d, d[base] * m) for m in grid]
                x, lo, hi = ([100 * p[k] for p in pts] for k in ("saving", "fail_lo", "fail_hi"))
                chosen = base == HIGHLIGHT[res]
                ax.plot(x, lo, color=common.COLOR_NEUTRAL if chosen else MUTED, lw=2 if chosen else 1.2, zorder=3 if chosen else 2)
                if chosen:
                    ax.fill_between(x, lo, hi, color=common.COLOR_NEUTRAL, alpha=0.15, lw=0)
                    for m, offset, ha in ((1.0, (7, -3), "left"), (2.0, (0, 7), "center")):
                        p = score(d, d[base] * m)
                        ax.annotate(f"{base} ×{m:g}", (100 * p["saving"], 100 * p["fail_lo"]), xytext=offset,
                                    textcoords="offset points", fontsize=7.5, ha=ha, color="#333333")
                        ax.plot(100 * p["saving"], 100 * p["fail_lo"], "o", ms=5, color=common.COLOR_NEUTRAL, zorder=4)
            for name, r, mk in (("default at protocol time", d["default"], "X"), ("revised default", d["revised"], "D"), ("VPA", d["vpa"], "s"), ("perfect forecast", d["need"], "*")):
                p = score(d, r)
                ax.plot(100 * p["saving"], 100 * p["fail_lo"], mk, ms=9 if mk == "*" else 6, color="black", zorder=5, label=name)
            ax.set_title(f"{LABEL[ds]}: {'CPU' if res == 'cpu' else 'memory'} (n = {len(d):,})")
            ax.set_xlabel("request saved, weighted by size (%)")
            ax.set_ylim(bottom=-2)
            if j == 0:
                ax.set_ylabel("containers that needed more (%)")
    axes[0, 0].legend(loc="upper left")
    fig.tight_layout()
    common.save(fig, "fig12_trace_tradeoff", """
Savings against failures on production traces, for margins from 1x to 3x (right to
left). Blue: the observed maximum. Grey: the other statistics. The
shaded band runs from certain failures to certain plus unresolved ones; it is absent
where usage was not capped. Each service counts once.""")


def fig_coverage(plt, cov):
    sources = ["other services, same period", "same services, earlier period", "other dataset"]
    colors = ["#0072B2", "#E69F00", "#D55E00"]
    fig, axes = plt.subplots(1, 4, figsize=(11, 3.4), sharey=True)
    for ax, ((ds, res), g) in zip(axes, cov.groupby(["dataset", "resource"], sort=False)):
        for k, (src, color) in enumerate(zip(sources, colors)):
            q = g[g.calibrated_on == src]
            x = np.arange(len(q)) + (k - 1) * 0.2
            ax.vlines(x, 100 * q.wilson_lo, 100 * q.wilson_hi, color=color, lw=1.5)
            ax.plot(x, 100 * q.fail_lo, "o", ms=5, color=color, label=src)
        for i, a in enumerate((0.01, 0.05, 0.10)):
            ax.hlines(100 * a, i - 0.36, i + 0.36, color="black", lw=1.2, label="target" if i == 0 else None)
        ax.set_xticks(range(3), ["1%", "5%", "10%"])
        ax.set_xlabel("target failure rate")
        ax.set_title(f"{LABEL[ds]}: {'CPU' if res == 'cpu' else 'memory'}")
    axes[0].set_ylim(-0.8, 30)
    axes[0].set_ylabel("containers that needed more (%)")
    handles, labels = axes[0].get_legend_handles_labels()
    fig.legend(handles, labels, loc="lower center", ncol=4, bbox_to_anchor=(0.5, -0.08))
    fig.tight_layout()
    common.save(fig, "fig13_conformal_coverage", """
Failure rate of conformal margins against their target (black), by what they were
calibrated on. Points are certain failures; lines are 95% Wilson intervals, extended
upwards by unresolved cases and cut at 30%.""")


def fig_equal_reliability(plt, eq):
    fig, axes = plt.subplots(1, 4, figsize=(11, 3), sharey=True)
    for ax, ((ds, res), g) in zip(axes, eq.groupby(["dataset", "resource"], sort=False)):
        g = g.set_index("base").loc[["max", "p99", "mean+3sd", "p95", "p90", "p50", "mean"]]
        v = 100 * g["saving"]
        shown = v.clip(lower=-60)
        best = v.idxmax()
        ax.barh(g.index, shown, height=0.62, color=[common.COLOR_NEUTRAL if b == best else MUTED for b in g.index])
        for i, (b, x) in enumerate(v.items()):
            text = f"{x:.0f}%".replace("-", "−")
            ax.text(max(shown[b], 0) + 2, i, f"{text}  (×{g.loc[b, 'margin']:.2f})", va="center", fontsize=7.5)
        ax.axvline(0, color="#333333", lw=0.8)
        ax.set_xlim(-62, 135)
        ax.set_xticks([-50, 0, 50])
        ax.grid(axis="y", visible=False)
        ax.set_title(f"{LABEL[ds]}: {'CPU' if res == 'cpu' else 'memory'}")
        ax.set_xlabel("request saved (%)")
    fig.tight_layout()
    common.save(fig, "fig15_equal_reliability", """
What each statistic saves once its margin (in brackets) is calibrated to a 5% failure
rate, judged on services not used for calibration. Bars are cut at -60%. The maximum
is the cheapest base in all four cases.""")


def fig_drift(plt, d):
    fig, axes = plt.subplots(1, 4, figsize=(11, 3.2))
    marks = {"static": ("X", "black"), "daily": ("D", "black"), "shift-aware": ("^", common.COLOR_RISK),
             "adaptive conformal": ("o", "#009E73"), "VPA": ("s", "black")}
    for ax, ((ds, res), g) in zip(axes, d.groupby(["dataset", "resource"], sort=False)):
        sweep = g[g.policy == "daily, margin sweep"]
        ax.plot(100 * sweep.reserved, 100 * sweep.fail_lo, color=common.COLOR_NEUTRAL, lw=2, label="daily, margin 1 to 2")
        for name, (mk, color) in marks.items():
            r = g[g.policy == name].iloc[0]
            ax.plot(100 * r.reserved, 100 * r.fail_lo, mk, color=color, ms=6, label=name, zorder=4)
        ax.set_yscale("log")
        ax.set_yticks([0.1, 0.3, 1, 3, 10, 30], ["0.1", "0.3", "1", "3", "10", "30"])
        ax.set_ylim(0.08, 40)
        ax.minorticks_off()
        ax.set_title(f"{LABEL[ds]}: {'CPU' if res == 'cpu' else 'memory'}")
        ax.set_xlabel("reserved, of declared (%)")
    axes[0].set_ylabel("failing service-days (%)")
    handles, labels = axes[0].get_legend_handles_labels()
    fig.legend(handles, labels, loc="lower center", ncol=6, bbox_to_anchor=(0.5, -0.1))
    fig.tight_layout()
    common.save(fig, "fig16_drift", """
Policies followed day by day. The line is the simplest policy, the maximum of the last
four days recomputed every day, at margins from 1 (left) to 2. Policies above the line
are worse than choosing another margin. Log scale; certain failures only.""")


def fig_windows(plt, win):
    fig, axes = plt.subplots(1, 2, figsize=(9, 3.4), sharey=True)
    for ax, kind, label in ((axes[0], "window", "history used (days, log scale)"), (axes[1], "horizon", "days since the recommendation (log scale)")):
        for (ds, res), g in win[win.kind == kind].groupby(["dataset", "resource"], sort=False):
            g = g.sort_values("hours")
            color = common.COLOR_NEUTRAL if ds == "google-2011" else common.COLOR_RISK
            ax.plot(g.hours / 24, 100 * g.fail_lo, "o-" if res == "cpu" else "s--", color=color, lw=1.8, ms=5,
                    label=f"{LABEL[ds]}, {'CPU' if res == 'cpu' else 'memory'}")
        ax.set_xscale("log")
        ticks = sorted(win[win.kind == kind].hours.unique() / 24)
        ax.set_xticks(ticks, [f"{t:g}" for t in ticks])
        ax.minorticks_off()
        ax.set_xlabel(label)
    axes[0].set_ylabel("failures of the protocol default (%)")
    axes[0].legend()
    axes[1].set_title("Google only", fontsize=9)
    fig.tight_layout()
    common.save(fig, "fig14_trace_windows", """
How often the default at protocol time (CPU p99 x1.25, memory max x1.25) was too
small, by the length of history it was fitted
on (left, always judged on the same two days) and by how long the recommendation was
left in place (right).""")


def main():
    data = {ds: load(ds) for ds in DATASETS}
    strat, cov, win, peaks, rep = strategies(data), coverage(data), windows(data), hidden_peaks(data), replicas()
    for t, name in ((strat, "strategies"), (cov, "conformal"), (win, "windows"), (peaks, "hidden_peaks"), (rep, "replicas")):
        common.write_table(t.set_index("dataset"), f"trace_{name}")
    plt = common.setup_matplotlib()
    fig_tradeoff(plt, data)
    fig_coverage(plt, cov)
    fig_windows(plt, win)
    fig_drift(plt, drift())
    eq = equal_reliability(data)
    fig_equal_reliability(plt, eq)
    for t, name in ((eq, "equal_reliability"), (revision(data), "revision"), (random_splits(data), "random_splits"),
                    (failure_causes(data), "failure_causes"), (packing(), "packing"), (provisioning(data), "provisioning"),
                    (drift(), "drift"), (drift_verdicts(drift()), "drift_hypotheses")):
        common.write_table(t.set_index("dataset"), f"trace_{name}")
    v = verdicts(data, strat, cov, win, rep)
    common.write_table(pd.DataFrame(v).set_index("hypothesis"), "trace_hypotheses")
    if "--quiet" not in sys.argv:
        for r in v:
            print(f"{r['hypothesis']:4} {r['dataset']:13} {r['resource']:7} {'supported' if r['supported'] else 'REFUTED  '}  {r['evidence']}")


if __name__ == "__main__":
    main()
