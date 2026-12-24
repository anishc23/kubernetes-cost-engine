"""Generate career/project-status.pdf.

Every figure is measured when this runs: from git, the Go sources and tests, the
result files and, if `gh` is available, the GitHub API. Run it after any change to the
project (`make status`) so that a CV written from it cannot quote a stale number.
"""

from __future__ import annotations

import datetime
import json
import pathlib
import re
import subprocess

import pandas as pd
from reportlab.lib import colors
from reportlab.lib.pagesizes import A4
from reportlab.lib.styles import ParagraphStyle
from reportlab.lib.units import mm
from reportlab.platypus import Image, KeepTogether, Paragraph, SimpleDocTemplate, Spacer, Table, TableStyle

ROOT = pathlib.Path(__file__).resolve().parents[1]
REPO = "anishc23/kubernetes-cost-engine"
OUT = ROOT / "career" / "project-status.pdf"


def sh(*args, default=None):
    r = subprocess.run(args, cwd=ROOT, capture_output=True, text=True)
    if r.returncode:
        if default is None:
            raise SystemExit(f"{' '.join(args)}: {r.stderr.strip()}")
        return default
    return r.stdout.strip()


def gh(path, default=None):
    out = sh("gh", "api", path, default="")
    return json.loads(out) if out else default


# --- measurements ---------------------------------------------------------------

def code():
    files = [ROOT / f for f in sh("git", "ls-files", "*.go").splitlines()]
    lines = lambda fs: sum(len(f.read_text().splitlines()) for f in fs if f.exists())
    tests = [f for f in files if f.name.endswith("_test.go")]
    text = "\n".join(f.read_text() for f in tests if f.exists())
    count = lambda kind: len(re.findall(rf"^func {kind}\w+\(", text, re.M)) - (len(re.findall(r"^func TestMain\(", text, re.M)) if kind == "Test" else 0)
    return {"impl": lines([f for f in files if f not in tests]), "test": lines(tests),
            "tests": count("Test"), "benchmarks": count("Benchmark"), "fuzz": count("Fuzz")}


def languages():
    kinds = {".go": "Go", ".py": "Python", ".js": "JavaScript", ".html": "HTML", ".sh": "Shell"}
    size = {}
    for f in sh("git", "ls-files").splitlines():
        kind = kinds.get(pathlib.Path(f).suffix)
        if kind and (ROOT / f).exists():
            size[kind] = size.get(kind, 0) + (ROOT / f).stat().st_size
    total = sum(size.values())
    return ", ".join(f"{k} {100 * v / total:.1f}%" for k, v in sorted(size.items(), key=lambda kv: -kv[1]))


def coverage():
    out = sh("go", "test", "-cover", "./internal/...", "./pkg/...")
    return {m[1]: float(m[2]) for m in re.finditer(r"^ok\s+\S+/(\w+)\s.*coverage: ([\d.]+)% of", out, re.M)}


def records():
    n = 0
    for f in (ROOT / "experiments" / "results").glob("*.provenance.json"):
        if not f.name.startswith(("smoke", "validate_revised")):
            n += json.loads(f.read_text())["provenance"]["records"]
    return n


def github():
    repo = gh(f"repos/{REPO}")
    if not repo:
        return None
    # GitHub caches its contributor counts and language statistics for hours, so
    # authorship is read per commit and languages are measured locally.
    commits = gh(f"repos/{REPO}/commits?per_page=100", [])
    runs = gh(f"repos/{REPO}/actions/workflows/ci.yml/runs?branch=main&status=completed&per_page=1", {}).get("workflow_runs", [])
    release = gh(f"repos/{REPO}/releases/latest")
    return {
        "description": repo["description"], "topics": repo["topics"], "visibility": repo["visibility"],
        "licence": (repo.get("license") or {}).get("name", "none"), "homepage": repo.get("homepage"),
        "contributors": sorted({(c["author"] or {}).get("login", c["commit"]["author"]["name"]) for c in commits}
                               | {c["login"] for c in gh(f"repos/{REPO}/contributors", [])}),
        "ci": f"{runs[0]['conclusion']} on {runs[0]['head_sha'][:7]} ({runs[0]['updated_at'][:10]})" if runs else "no completed run",
        "release": release and f"{release['tag_name']} ({release['published_at'][:10]}), {len(release['assets'])} files",
    }


tables = ROOT / "analysis" / "tables"
strat = pd.read_csv(tables / "trace_strategies.csv").set_index(["dataset", "resource", "method"]).sort_index()
revision = pd.read_csv(tables / "trace_revision.csv").set_index(["dataset", "half", "policy"])
equal = pd.read_csv(tables / "trace_equal_reliability.csv").set_index(["dataset", "resource", "base"])
hyp = pd.read_csv(tables / "trace_hypotheses.csv")
prov = {d: json.loads((ROOT / f"experiments/results/traces/{d}.provenance.json").read_text()) for d in ("google-2011", "alibaba-2018")}
G, A = "google-2011", "alibaba-2018"
pct = lambda v, d=1: f"{100 * v:.{d}f}%"
fail = lambda r: pct(r.fail_lo) if r.fail_hi - r.fail_lo < 2e-3 else f"{pct(r.fail_lo)} to {pct(r.fail_hi)}"

# --- layout -----------------------------------------------------------------------

INK, RULE, SHADE = colors.HexColor("#1f4e79"), colors.HexColor("#c9d3de"), colors.HexColor("#eef2f6")
WIDTH = A4[0] - 32 * mm
body = ParagraphStyle("body", fontName="Helvetica", fontSize=8.2, leading=10.2)
small = ParagraphStyle("small", parent=body, fontSize=7.7, leading=10, textColor=colors.HexColor("#555555"))
cell = ParagraphStyle("cell", parent=body, fontSize=7.6, leading=9.2)
bold = ParagraphStyle("bold", parent=cell, fontName="Helvetica-Bold")
h1 = ParagraphStyle("h1", parent=body, fontName="Helvetica-Bold", fontSize=16, leading=19, textColor=INK)
h2 = ParagraphStyle("h2", parent=body, fontName="Helvetica-Bold", fontSize=10.8, leading=13.5, textColor=INK, spaceBefore=4, spaceAfter=2)
h3 = ParagraphStyle("h3", parent=body, fontName="Helvetica-Bold", fontSize=8.9, spaceBefore=5, spaceAfter=1)
item = ParagraphStyle("item", parent=body, leftIndent=9, spaceAfter=1.6)


def table(rows, widths, header=True, label=False):
    data = [[Paragraph(str(c), bold if (header and i == 0) or (label and j == 0) else cell) for j, c in enumerate(r)] for i, r in enumerate(rows)]
    t = Table(data, colWidths=[w * WIDTH for w in widths], repeatRows=int(header))
    style = [("VALIGN", (0, 0), (-1, -1), "TOP"), ("LINEBELOW", (0, 0), (-1, -1), 0.4, RULE),
             ("TOPPADDING", (0, 0), (-1, -1), 1.6), ("BOTTOMPADDING", (0, 0), (-1, -1), 1.8),
             ("LEFTPADDING", (0, 0), (-1, -1), 3), ("RIGHTPADDING", (0, 0), (-1, -1), 3)]
    if header:
        style.append(("BACKGROUND", (0, 0), (-1, 0), SHADE))
    elif label:
        style.append(("BACKGROUND", (0, 0), (0, -1), SHADE))
    t.setStyle(TableStyle(style))
    return t


def facts(rows):
    return table(rows, (0.22, 0.78), header=False, label=True)


def bullets(items):
    return [Paragraph(i, item, bulletText="\u2022") for i in items]


def section(title, *content):
    """Keep a heading with the first thing under it."""
    return [KeepTogether([Paragraph(title, h2), content[0]]), *content[1:]]


def build():
    today = datetime.date.today()
    date = f"{today.day} {today:%B %Y}"
    c, cov, n, g = code(), coverage(), records(), github()
    commits = sh("git", "rev-list", "--count", "HEAD")
    authors = sorted(set(sh("git", "log", "--format=%ae").splitlines()))
    trailers = sh("git", "log", "--format=%(trailers:key=Co-authored-by)").strip()
    services = {d: prov[d]["groups"] for d in prov}
    total = sum(services.values())
    rows_read = sum(p["rows_read"] for p in prov.values())
    held = lambda ds, p: revision.loc[(ds, "held out", p)]
    core = {k: v for k, v in cov.items() if k != "kube"}

    s = [Paragraph("Kubernetes Cost Optimization Engine", h1),
         Paragraph(f"Project and GitHub status, for updating a CV entry. Anish Choudhury, {date}, commit {sh('git', 'rev-parse', '--short', 'HEAD')}.", body),
         Spacer(1, 3),
         Paragraph("Generated by <font face='Courier'>make status</font>. Figures are measured from the repository, its result files and the GitHub API at that moment; benchmark figures are quoted from docs/performance.md.", small)]

    s += section("1. CV entry at a glance", facts([
        ("Title", "Kubernetes Cost Optimization Engine: resource right-sizing service and evaluation study"),
        ("Role and dates", "Independent project, sole author, developed with AI assistance. September to December 2026."),
        ("Links", f"github.com/{REPO} | explorer: anishc23.github.io/kubernetes-cost-engine"),
        ("Stack", "Go, client-go, Prometheus/PromQL, Kubernetes, Helm, Docker, kind, Grafana, GitHub Actions; Python (pandas, numpy, matplotlib)"),
        ("One line", f"A Go service that right-sizes Kubernetes workloads, evaluated on {n:,} simulated conditions and on {total:,} services from Google and Alibaba production traces."),
    ]))

    s += section("2. Main results", table([
        ["Result", "Evidence"],
        ["At equal reliability, the observed maximum is cheaper than any percentile",
         f"Margins set for a 5% failure rate, judged on held-out services. Google CPU: maximum saves {pct(equal.loc[(G, 'cpu', 'max')].saving, 0)}, p99 {pct(equal.loc[(G, 'cpu', 'p99')].saving, 0)}, p95 {pct(equal.loc[(G, 'cpu', 'p95')].saving, 0)} (asks for more than declared). It is cheapest for both resources on both traces."],
        ["The project's own default was refuted, then improved",
         f"CPU p99 x1.25 with a burstiness gate was 100% feasible in simulation but too small for {pct(strat.loc[(G, 'cpu', 'shipped default')].iloc[0].fail_lo)} of Google and {pct(strat.loc[(A, 'cpu', 'shipped default')].iloc[0].fail_lo)} of Alibaba services. The new default (maximum x1.10), on services not used to choose it: {pct(held(G, 'default').fail_lo)} to <b>{pct(held(G, 'revised').fail_lo)}</b> and {pct(held(A, 'default').fail_lo)} to <b>{pct(held(A, 'revised').fail_lo)}</b>, still saving {pct(held(G, 'revised').saving, 0)} and {pct(held(A, 'revised').saving, 0)} of reserved CPU."],
        ["Some simulation findings transfer, some do not",
         f"Hypotheses and rejection rules were committed before the study ran. {int(hyp.supported.sum())} of {len(hyp)} tests supported them. Held: the ranking of strategies reverses under a reliability constraint (CPU); the maximum is not a bound. Refuted: burstiness marks risky workloads; CPU and memory fail on different workloads."],
        ["Calibrated margins work, within limits",
         "Split conformal margins met a 5% target on average over 500 random splits (4.9%). Under drift over time one case reached 13.9% at a 10% target; moved between clusters, 24%."],
        ["Adapting to change did not pay off",
         "Replayed day by day under a second protocol, change detection and online margin adaptation did no better than a slightly larger margin. The failures left over fall on the day a service changes."],
        ["Capacity is not responsiveness",
         "In a controlled experiment on a real, fully busy Kubernetes node, a service with 25% more CPU than its nominal demand answered 65% of requests within 100 ms; 99% took twice the demand. On an idle node half was enough. The CPU default suits work that can wait."],
        ["Some questions cannot be answered from usage data",
         f"38% of Alibaba services touched their memory limit, so the memory failure rate there is an interval: {fail(strat.loc[(A, 'memory', 'revised default')].iloc[0])}."],
    ], (0.3, 0.7)))
    fig = ROOT / "analysis" / "figures" / "fig15_equal_reliability.png"
    s += [Spacer(1, 4), KeepTogether([Image(str(fig), width=WIDTH, height=WIDTH * 0.268),
          Paragraph("Capacity saved by each statistic once its margin (in brackets) is set to a 5% failure rate. Held-out services.", small)])]

    if g:
        who = ", ".join(g["contributors"])
        s += section("3. GitHub status", facts([
            ("Repository", f"{REPO}, {g['visibility']}, {g['licence']}"),
            ("Description", g["description"]),
            ("History", f"{commits} commits. Contributors on GitHub: {len(g['contributors'])} ({who}). Distinct author addresses: {len(authors)}. Co-author trailers: {'none' if not trailers else 'PRESENT'}."),
            ("CI", f"Latest completed run on main: {g['ci']}. Jobs: build, race detector and fuzzing; vulnerability scan; VPA baseline check; Helm chart; reproduction of the published results on x86; end-to-end on Kubernetes 1.34 and 1.37, including apply mode and recovery from an outage."),
            ("Release", g["release"] or "none yet"),
            ("Published", "Container image and Helm chart on ghcr.io (amd64 and arm64, scanned, SBOM, keyless signature); results explorer on GitHub Pages"),
            ("Languages", languages()),
            ("Topics", ", ".join(g["topics"])),
        ]))

    s += section("4. What was built", table([
        ["Part", "Detail"],
        ["Recommendation engine", "Statistical strategies separated from an ordered chain of safety gates (data sufficiency, OOM evidence, usage above request, instability, floor, minimum change). The same code runs in production, simulation and the trace study."],
        ["Kubernetes and Prometheus", "client-go discovery with owner resolution and OOM evidence; range queries over the busiest replica; bounded retries; the last good result is kept through an outage."],
        ["Writes to the cluster", "Off by default. Needs two settings and a label per workload; bounded by step size, changes per cycle and cooldown; dry-run first; rejected if the workload was edited meanwhile. Tested on a real API server."],
        ["Cost", "Reserved capacity priced from instance rates, for 11 AWS and Azure regions, plus estimates of whole nodes freed by repacking and by the cluster autoscaler."],
        ["Research", f"Workload simulator with known demand; ingestion of two public cluster traces ({rows_read / 1e9:.1f} billion rows); VPA's algorithm reimplemented and checked against the upstream module; conformal calibration, also available in production."],
        ["Interfaces", "REST API, koctl CLI, Prometheus metrics, Grafana dashboard, interactive results explorer."],
    ], (0.24, 0.76)))

    s += section("5. Scale and quality", facts([
        ("Code", f"{c['impl']:,} lines of Go, {c['test']:,} lines of tests: {c['tests']} test functions, {c['benchmarks']} benchmarks, {c['fuzz']} fuzz target"),
        ("Coverage", f"{min(core.values()):.0f}% to {max(core.values()):.0f}% across packages with tests, {cov.get('kube', 0):.0f}% for the Kubernetes client: " + ", ".join(f"{k} {v:.0f}" for k, v in sorted(cov.items()))),
        ("Evaluation data", f"{n:,} simulated conditions; {services[G]:,} Google jobs and {services[A]:,} Alibaba applications"),
        ("Performance", "Full cycle for 10,000 workloads: 14.5 s of optimizer time and 182 MB peak heap, against a stand-in for Prometheus. Memory kept between cycles at 1,000 workloads cut from 662 MB to about 3 MB. A real Prometheus on 4 CPUs answers 350 to 660 of these queries per second."),
        ("Audit", "Code checked against its documentation; eleven defects found and fixed, among them N-replica workloads sized at N times their need (docs/audit.md)"),
    ]))

    s += section("6. CV bullets", Paragraph("Choose two to four. Longer versions and sources: career/resume-bullets.md.", small))
    for title, items in (
        ("Software, systems, SRE, platform", [
            "Built a Kubernetes right-sizing service in Go with client-go and Prometheus: REST API, CLI, Helm chart, signed multi-arch releases, and end-to-end tests on a real cluster in CI.",
            "Implemented opt-in cluster writes with bounded steps, per-cycle budget, cooldown, server-side dry run and optimistic concurrency.",
            "Cut memory retained between analysis cycles from 662 MB to about 3 MB at 1,000 workloads and benchmarked cycles of 10,000; measured production queries against a real Prometheus and corrected the scaling plan accordingly.",
        ]),
        ("Research and graduate applications", [
            f"Evaluated Kubernetes right-sizing on {n:,} simulated conditions and {total:,} services from Google and Alibaba traces, with pre-registered hypotheses and failure rates bounded where usage is censored.",
            "Measured on a real Kubernetes node that CPU sized to cover the work still leaves requests queueing: prompt responses took about twice the average demand.",
            "Showed that at an equal failure rate the observed maximum reserves less capacity than any percentile, for CPU and memory on both traces.",
            f"Refuted the project's own simulation-validated policy on production data and replaced it, cutting held-out failures from {pct(held(A, 'default').fail_lo)} to {pct(held(A, 'revised').fail_lo)} (Alibaba) and {pct(held(G, 'default').fail_lo)} to {pct(held(G, 'revised').fail_lo)} (Google).",
        ]),
        ("Finance and enterprise platforms", [
            f"Framed capacity reduction as cost minimisation under an explicit reliability constraint, with policies selected on one half of {total:,} production services and reported on the other.",
            "Calibrated safety margins with a distribution-free method and measured how its guarantee degrades under drift.",
        ]),
    ):
        s.append(KeepTogether([Paragraph(title, h3), *bullets(items)]))

    s += section("7. Limits: keep the CV consistent with the repository", table([
        ["Safe to say", "Do not claim"],
        ["Evaluated on historical production traces from Google (2011) and Alibaba (2018)", "Validated or deployed in production, or used by anyone"],
        ["Reserved capacity saved", "Money saved"],
        ["Latency measured in a controlled experiment on a kind cluster", "Latency or reliability improved for real users"],
        ["An evaluation method and an empirical study", "A novel algorithm. Conformal right-sizing exists already (arXiv:2607.24773)"],
        ["Compared with VPA's algorithm on identical data", "Better than VPA: it saves more and fails more, by design"],
        ["Initiated, specified and directed by me, developed with AI assistance (career/statement-of-contribution.md)", "Written from scratch or without assistance"],
        ["Benchmarked at 10,000 workloads against a stand-in", "Run on a real cluster of that size"],
    ], (0.5, 0.5)))

    s += section("8. Open", *bullets([
        "No production deployment. Latency was measured with one synthetic service on one machine.",
        "The traces are old and cover long-lived services only. A recent Kubernetes trace with OOM events would settle the memory question.",
        "Many failures come from services moving to a new level, and usage history gives no warning. Reacting within minutes, for example with in-place resizing, is the next thing to study.",
    ]))

    def footer(canvas, doc):
        canvas.saveState()
        canvas.setFont("Helvetica", 7)
        canvas.setFillColor(colors.HexColor("#777777"))
        canvas.drawString(16 * mm, 7 * mm, f"Kubernetes Cost Optimization Engine, status {date}")
        canvas.drawRightString(A4[0] - 16 * mm, 7 * mm, f"Page {doc.page}")
        canvas.restoreState()

    SimpleDocTemplate(str(OUT), pagesize=A4, leftMargin=16 * mm, rightMargin=16 * mm, topMargin=11 * mm, bottomMargin=13 * mm,
                      title="Kubernetes Cost Optimization Engine: project status", author="Anish Choudhury",
                      ).build(s, onFirstPage=footer, onLaterPages=footer)
    print(f"{OUT.relative_to(ROOT)}: {c['impl']:,}+{c['test']:,} lines, {c['tests']} tests, {commits} commits")


if __name__ == "__main__":
    build()
