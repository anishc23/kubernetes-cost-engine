"use strict";

const $ = (id) => document.getElementById(id);
const pct = (v, digits = 0) => {
  const s = (Math.abs(v) * 100).toFixed(digits);
  return `${v < 0 && Number(s) !== 0 ? "−" : ""}${s}%`;
};
const names = { mean: "Mean", p50: "p50", p90: "p90", p95: "p95", p99: "p99", max: "Maximum" };
const state = { ds: "google-2011", res: "cpu", base: "max", m: 2 };
let data;

const interval = (lo, hi) => (hi - lo < 0.0005 ? pct(lo, 1) : `${pct(lo, 1)} to ${pct(hi, 1)}`);

function segmented(id, options, key) {
  $(id).replaceChildren(...options.map(([value, label]) => {
    const b = document.createElement("button");
    b.type = "button";
    b.textContent = label;
    b.dataset.value = value;
    b.addEventListener("click", () => { state[key] = value; render(); });
    return b;
  }));
}

function el(name, attrs, text) {
  const e = document.createElementNS("http://www.w3.org/2000/svg", name);
  for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, v);
  if (text !== undefined) e.textContent = text;
  return e;
}

function table(target, head, rows) {
  const t = document.createElement("table");
  const tr = document.createElement("tr");
  for (const [label, cls] of head) {
    const th = document.createElement("th");
    th.textContent = label; th.className = cls || ""; th.scope = "col";
    tr.append(th);
  }
  t.append(tr);
  for (const row of rows) {
    const r = document.createElement("tr");
    row.forEach((cell, i) => {
      const td = document.createElement("td");
      const [text, cls] = Array.isArray(cell) ? cell : [cell, head[i][1]];
      td.textContent = text; td.className = cls || "";
      r.append(td);
    });
    t.append(r);
  }
  $(target).replaceChildren(t);
}

function chart(set) {
  const W = 960, H = 400, L = 56, R = 24, T = 26, B = 46;
  // The x range covers every curve, so that switching statistic moves the
  // highlighted line and not the axes.
  const points = Object.values(set.curves).flat().concat(Object.values(set.references));
  const visible = points.filter((p) => p[0] > -0.6);
  const x0 = Math.floor(Math.min(...visible.map((p) => p[0])) * 10) / 10;
  const x1 = Math.ceil(Math.max(...visible.map((p) => p[0])) * 10) / 10;
  const step = 0.2;
  const y1 = Math.ceil(Math.max(...visible.map((p) => p[2])) / step) * step;
  const x = (v) => L + ((v - x0) / (x1 - x0)) * (W - L - R);
  const y = (v) => H - B - (v / y1) * (H - T - B);

  const svg = el("svg", { viewBox: `0 0 ${W} ${H}`, role: "img", "aria-label": "Share of containers that needed more than the request, against request saved" });
  for (let v = 0; v <= y1 + 1e-9; v += step) {
    svg.append(el("line", { x1: L, x2: W - R, y1: y(v), y2: y(v), stroke: "var(--line)" }));
    svg.append(el("text", { x: L - 8, y: y(v) + 4, "text-anchor": "end" }, pct(v)));
  }
  for (let v = x0; v <= x1 + 1e-9; v += (x1 - x0) > 1 ? 0.2 : 0.1) {
    svg.append(el("text", { x: x(v), y: H - B + 20, "text-anchor": "middle" }, pct(v)));
  }
  svg.append(el("text", { x: L, y: 14 }, "Containers that needed more"));
  svg.append(el("text", { x: W - R, y: H - 6, "text-anchor": "end" }, "Request saved, weighted by size"));

  const line = (pts, i) => pts.map((p, k) => `${k ? "L" : "M"}${x(p[0]).toFixed(1)},${y(p[i]).toFixed(1)}`).join("");
  for (const [base, all] of Object.entries(set.curves)) {
    if (base === state.base) continue;
    const pts = all.filter((p) => p[0] >= x0);
    svg.append(el("path", { d: line(pts, 1), fill: "none", stroke: "var(--mute)", "stroke-width": 1.5 }));
  }
  const chosen = set.curves[state.base].filter((p) => p[0] >= x0);
  const band = line(chosen, 2) + chosen.slice().reverse().map((p) => `L${x(p[0]).toFixed(1)},${y(p[1]).toFixed(1)}`).join("") + "Z";
  svg.append(el("path", { d: band, fill: "var(--accent)", "fill-opacity": 0.15 }));
  svg.append(el("path", { d: line(chosen, 1), fill: "none", stroke: "var(--accent)", "stroke-width": 2 }));

  const box = $("chart");
  const tip = document.createElement("div");
  tip.className = "tip"; tip.hidden = true;
  const hover = (node, px, py, text) => {
    const show = () => {
      tip.textContent = text; tip.hidden = false;
      tip.style.left = `${Math.min(0.86, Math.max(0.14, px / W)) * svg.clientWidth}px`;
      tip.style.top = `${(py / H) * svg.clientHeight}px`;
    };
    node.addEventListener("pointerenter", show);
    node.addEventListener("pointerleave", () => { tip.hidden = true; });
  };

  for (const [base, all] of Object.entries(set.curves)) {
    all.forEach((p, k) => {
      if (p[0] < x0) return;
      const c = el("circle", { cx: x(p[0]), cy: y(p[1]), r: base === state.base ? 9 : 5, fill: "transparent" });
      hover(c, x(p[0]), y(p[1]), `${names[base]} × ${data.margins[k].toFixed(2)}: saves ${pct(p[0])}, fails ${interval(p[1], p[2])}`);
      c.addEventListener("click", () => { state.base = base; state.m = k; render(); });
      svg.append(c);
    });
  }
  // Labels sit above or below their mark, whichever keeps them inside the plot and
  // off the previous label.
  const taken = [];
  for (const [name, p] of Object.entries(set.references)) {
    if (p[0] < x0) continue;
    const cx = x(p[0]), cy = y(p[1]);
    svg.append(el("rect", { x: cx - 5, y: cy - 5, width: 10, height: 10, fill: "var(--ink)", stroke: "var(--surface)", "stroke-width": 2, transform: `rotate(45 ${cx} ${cy})` }));
    let ly = cy - 12;
    while (ly < T + 6 || taken.some((t) => Math.abs(t.x - cx) < 130 && Math.abs(t.y - ly) < 15)) ly += 16;
    taken.push({ x: cx, y: ly });
    const anchor = cx > W - 130 ? "end" : cx < L + 60 ? "start" : "middle";
    svg.append(el("text", { x: cx, y: ly, "text-anchor": anchor, class: "strong" }, name));
    const hit = el("circle", { cx, cy, r: 12, fill: "transparent" });
    hover(hit, cx, cy, `${name}: saves ${pct(p[0])}, fails ${interval(p[1], p[2])}`);
    svg.append(hit);
  }
  const now = set.curves[state.base][state.m];
  if (now[0] >= x0) svg.append(el("circle", { cx: x(now[0]), cy: y(now[1]), r: 6, fill: "var(--accent)", stroke: "var(--surface)", "stroke-width": 2, "pointer-events": "none" }));
  box.replaceChildren(svg, tip);
}

function render() {
  for (const [id, key] of [["ds", "ds"], ["res", "res"], ["base", "base"]]) {
    for (const b of $(id).children) b.setAttribute("aria-pressed", String(b.dataset.value === state[key]));
  }
  const margin = data.margins[state.m];
  $("margin").value = state.m;
  $("mlabel").textContent = `${margin.toFixed(2)}×`;
  const trace = data.traces[state.ds];
  const set = trace[state.res];
  const [saving, lo, hi, ciLo, ciHi] = set.curves[state.base][state.m];

  $("stats").replaceChildren(...[
    [pct(saving), saving < 0 ? "change in reserved capacity: this asks for more than was declared" : `of reserved ${state.res === "cpu" ? "CPU" : "memory"} given back`],
    [interval(lo, hi), state.res === "cpu" ? "of containers would have lost over 1% of their CPU work" : "of containers would have outgrown their memory", `95% interval ${interval(ciLo, ciHi)}`],
    [set.containers.toLocaleString("en"), `independent services in the ${trace.label} trace`],
  ].map(([big, small, extra]) => {
    const d = document.createElement("div");
    d.className = "stat";
    const b = document.createElement("b"); b.textContent = big;
    const s = document.createElement("span"); s.textContent = extra ? `${small} (${extra})` : small;
    d.append(b, s);
    return d;
  }));
  chart(set);
  $("caveat").textContent = "Each line is one statistic as the margin grows from 1× to 3×, right to left; the blue one is selected. Diamonds are complete policies. " +
    (hi - lo > 0.0005 || state.ds === "alibaba-2018"
      ? "In this trace usage stops at the container's limit, so for containers that reached it the true need is unknown. The shaded band spans the best and worst case."
      : "In this trace usage could exceed the request, so failures are observed directly.");

  table("table", [["Statistic"], ["Margin", "num"], ["Saved", "num"], ["Fails", "num"]],
    Object.entries(set.curves).flatMap(([b, pts]) => [0, 3, 5, 10, 20].map((k) => [names[b], `${data.margins[k].toFixed(2)}×`, pct(pts[k][0], 1), interval(pts[k][1], pts[k][2])]))
      .concat(Object.entries(set.references).map(([n, p]) => [n, "", pct(p[0], 1), interval(p[1], p[2])])));

  const labels = { static: "Set once", daily: "Reset daily (shipped rule)", "shift-aware": "Reset daily, with level-shift detection", "adaptive conformal": "Reset daily, margin adapted to a 5% target", VPA: "VPA" };
  table("drift", [["Policy"], ["Days it was too small", "num"], ["Reserved, of declared", "num"], ["Days the request changed", "num"]],
    Object.entries(labels).map(([p, l]) => {
      const r = data.drift.find((e) => e.dataset === state.ds && e.resource === state.res && e.policy === p);
      return [l, pct(r.fail, 1), pct(r.reserved), pct(r.changes)];
    }));

  const syn = data.synthetic;
  const k = syn.margins.reduce((best, v, i) => (Math.abs(v - margin) < Math.abs(syn.margins[best] - margin) ? i : best), 0);
  table("synthetic", [["Workload"], ["Saved", "num"], [`Runs that stayed within limits, ${names[state.base]} × ${syn.margins[k]}`, "num"]],
    syn.classes.map((c) => {
      const [s, ok] = syn[state.res][state.base][c][k];
      return [c, pct(s), [`${ok === 1 ? "✓" : "✕"} ${pct(ok)}`, `num ${ok === 1 ? "yes" : "no"}`]];
    }));
}

fetch("data.json").then((r) => {
  if (!r.ok) throw new Error(`data.json: ${r.status}`);
  return r.json();
}).then((d) => {
  data = d;
  segmented("ds", Object.entries(d.traces).map(([k, v]) => [k, v.label]), "ds");
  segmented("res", [["cpu", "CPU"], ["memory", "Memory"]], "res");
  segmented("base", Object.entries(names), "base");
  $("margin").max = d.margins.length - 1;
  $("margin").addEventListener("input", (e) => { state.m = Number(e.target.value); render(); });
  const cell = (ds, res, base) => {
    const r = d.equal.find((e) => e.dataset === ds && e.resource === res && e.base === base);
    return `${pct(r.saving)} at ${r.margin.toFixed(2)}×`;
  };
  const cases = Object.entries(d.traces).flatMap(([ds, t]) => [["cpu", "CPU"], ["memory", "memory"]].map(([res, l]) => [ds, res, `${t.label}, ${l}`]));
  table("equal", [["Statistic"], ...cases.map((c) => [c[2], "num"])],
    Object.entries(names).map(([b, n]) => [b === "max" ? [n, "yes"] : n, ...cases.map(([ds, res]) => (b === "max" ? [cell(ds, res, b), "num yes"] : cell(ds, res, b)))]));
  table("ablation", [["Component"], ["State"], ["Median saving", "num"], ["Runs within limits", "num"], ["OOM kills per run", "num"], ["Runs", "num"]],
    d.ablations.map((a) => [a.component, a.state === "on" ? "On" : "Off", pct(a.saving, 1), pct(a.feasible, 1), a.kills.toFixed(1), a.n.toLocaleString("en")]));
  table("hyp", [["Hypothesis"], ["Trace"], ["Resource"], ["Result"], ["Evidence"]],
    d.hypotheses.map((h) => [`${h.hypothesis}: ${d.titles[h.hypothesis]}`, d.traces[h.dataset].label, h.resource === "cpu" ? "CPU" : h.resource,
      [h.supported ? "✓ Held" : "✕ Refuted", h.supported ? "yes" : "no"], h.evidence]));
  render();
}).catch((e) => { $("stats").textContent = `Could not load the results: ${e.message}`; });
