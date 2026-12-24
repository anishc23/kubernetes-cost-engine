"""Check that the published results can be reproduced and are quoted correctly.

1. Every synthetic experiment is run again and compared with the committed results.
2. Every trace table is recomputed from the committed per-service results.
3. The headline figures in the documents are compared with the data they come from.

Numbers may differ by 1 part in 10^9. Processors round differently (arm64 fuses
multiply-adds, x86 does not); the largest difference seen is 5 parts in 10^13.
Decisions and counts must be identical.
"""

from __future__ import annotations

import json
import pathlib
import subprocess
import sys
import tempfile

import numpy as np
import pandas as pd

import common
import live
import traces

ROOT = pathlib.Path(__file__).resolve().parents[2]
RESULTS = ROOT / "experiments" / "results"
TOLERANCE = 1e-9
problems: list[str] = []


def compare(name: str, want: pd.DataFrame, got: pd.DataFrame, tolerance=TOLERANCE):
    if list(want.columns) != list(got.columns) or len(want) != len(got):
        problems.append(f"{name}: shape {want.shape} became {got.shape}")
        return
    worst = 0.0
    for c in want.columns:
        a, b = want[c], got[c]
        if pd.api.types.is_float_dtype(a) and pd.api.types.is_numeric_dtype(b):
            a, b = a.to_numpy(float), b.to_numpy(float)
            same = (a == b) | (np.isnan(a) & np.isnan(b))
            with np.errstate(invalid="ignore"):
                gap = np.where(same, 0, np.abs(a - b) / np.maximum(np.abs(a), 1e-6))
            worst = max(worst, float(np.nanmax(gap, initial=0)))
            if np.isnan(gap).any() or gap.max(initial=0) > tolerance:
                problems.append(f"{name}: column {c} differs by up to {np.nanmax(gap):.2g}")
        elif not a.fillna("").astype(str).equals(b.fillna("").astype(str)):
            problems.append(f"{name}: column {c} differs")
    print(f"  {name}: {len(want):,} rows, largest relative difference {worst:.1g}")


def experiments():
    print("Synthetic experiments")
    with tempfile.TemporaryDirectory() as tmp:
        binary = pathlib.Path(tmp) / "experiment"
        subprocess.run(["go", "build", "-o", binary, "./cmd/experiment"], cwd=ROOT, check=True)
        total = 0
        for config in sorted((ROOT / "experiments" / "configs").glob("*.yaml")):
            subprocess.run([binary, "-config", config, "-out", tmp], cwd=ROOT, check=True, capture_output=True)
        for path in sorted(RESULTS.glob("*.csv.gz")):
            want = pd.read_csv(path)
            compare(path.name.removesuffix(".csv.gz"), want, pd.read_csv(pathlib.Path(tmp) / path.name))
            if not path.name.startswith(("smoke", "validate_revised")):
                total += len(want)
    return total


def tables():
    print("Trace and live tables")
    committed = {p.name: pd.read_csv(p) for p in common.TABLES_DIR.glob("*.csv") if p.name.startswith(("trace_", "live_"))}
    with tempfile.TemporaryDirectory() as tmp:
        keep = common.TABLES_DIR, common.FIGURES_DIR
        common.TABLES_DIR = common.FIGURES_DIR = pathlib.Path(tmp)
        try:
            sys.argv = ["verify", "--quiet"]
            traces.main()
            live.main(quiet=True)
        finally:
            common.TABLES_DIR, common.FIGURES_DIR = keep
        fresh = {p.name: pd.read_csv(p) for p in pathlib.Path(tmp).glob("*.csv")}
    if set(fresh) != set(committed):
        problems.append(f"tables differ: {sorted(set(fresh) ^ set(committed))}")
    for name in sorted(set(fresh) & set(committed)):
        # Tables are stored with four decimals, so a last-digit difference is allowed.
        a, b = committed[name], fresh[name]
        for c in a.select_dtypes("number"):
            b.loc[(a[c] - b[c]).abs() < 1.01e-4, c] = a[c]
        compare(name.removesuffix(".csv"), a, b)


def claims(conditions: int):
    print("Figures quoted in the documents")
    t = lambda n, *keys: pd.read_csv(common.TABLES_DIR / f"{n}.csv").set_index(list(keys)).sort_index()
    prov = {d: json.loads((RESULTS / "traces" / f"{d}.provenance.json").read_text()) for d in traces.DATASETS}
    G, A = traces.DATASETS
    rev, eq = t("trace_revision", "dataset", "half", "policy"), t("trace_equal_reliability", "dataset", "resource", "base")
    st, hyp = t("trace_strategies", "dataset", "resource", "method"), pd.read_csv(common.TABLES_DIR / "trace_hypotheses.csv")
    lat = t("live_latency", "condition", "ratio")
    mem = pd.concat([pd.read_csv(RESULTS / "live" / f) for f in ("memory.csv", "memory_repeat.csv")])
    pct = lambda v, n=1: f"{100 * v:.{n}f}%"
    held = lambda d, p, k="fail_lo": pct(rev.loc[(d, "held out", p), k])
    whole = lambda d, res, m, k="fail_lo": pct(st.loc[(d, res, m), k].iloc[0])
    within = lambda c, r: pct(lat.loc[(c, r), "within_100ms"], 0)
    readme, ext, report, drift, lives = "README.md", "research/external_validation.md", "research/technical_report.md", "research/drift.md", "research/live.md"
    d = t("trace_drift_hypotheses", "hypothesis")
    services = [prov[x]["groups"] for x in (G, A)]
    expected = [
        (readme, f"{conditions:,} conditions"), (report, f"{conditions:,}"),
        (readme, f"{sum(services):,} services"), (ext, f"{services[0]:,} jobs"), (ext, f"{services[1]:,} applications"),
        (readme, f"{sum(p['rows_read'] for p in prov.values()) / 1e9:.1f} billion usage rows"),
        (readme, f"**{held(G, 'revised')} / {held(A, 'revised')}**"), (readme, f"{held(G, 'default')} / {held(A, 'default')}"),
        (report, f"**{held(G, 'revised')}** | **{held(A, 'revised')}**"),
        (ext, f"**{held(G, 'revised')}**"), (ext, f"**{held(A, 'revised')}**"),
        (ext, f"{whole(G, 'cpu', 'shipped default')} of Google's jobs"), (ext, whole(A, "cpu", "shipped default")),
        (ext, whole(G, "cpu", "VPA")), (ext, whole(A, "cpu", "VPA")),
        (readme, f"{whole(A, 'memory', 'revised default')} to {whole(A, 'memory', 'revised default', 'fail_hi')}"),
        (ext, f"of which {int(hyp.supported.sum())}\nsupported"), (ext, f"{len(hyp)} tests"),
        (ext, f"The maximum saves {pct(eq.loc[(G, 'cpu', 'max'), 'saving'], 0)}"),
        (ext, f"reserving {pct(-eq.loc[(G, 'cpu', 'p95'), 'saving'], 0)} *more*"), (ext, f"margin of {eq.loc[(G, 'cpu', 'p95'), 'margin']:.1f}"),
        (lives, f"| 1.25 | 100% | {within('steady, contended', 1.25)} |"), (lives, f"| 1.1 | 100% | {within('steady, contended', 1.1)} |"),
        (readme, f"only {within('steady, contended', 1.25)} of requests"),
        (lives, f"{int(mem.killed.sum() - mem.labelled_oomkilled.sum())} of the {int(mem.killed.sum())} kills"),
        (drift, {7: "Seven"}.get(int(d.supported.sum()), "?") + " of"),
    ]
    for ds, res in ((G, "cpu"), (G, "memory"), (A, "cpu"), (A, "memory")):
        if eq.loc[(ds, res), "saving"].idxmax() != "max":
            problems.append(f"the maximum is no longer the cheapest base for {ds} {res}")
    bad = 0
    for doc, text in expected:
        if " ".join(text.split()) not in " ".join((ROOT / doc).read_text().split()):
            problems.append(f'{doc} does not say "{text}", which is what the data give')
            bad += 1
    print(f"  {len(expected) - bad} of {len(expected)} figures match")


def main():
    n = experiments()
    tables()
    claims(n)
    if problems:
        print("\nNOT REPRODUCED\n  " + "\n  ".join(problems))
        raise SystemExit(1)
    print("\nEverything reproduced.")


if __name__ == "__main__":
    main()
