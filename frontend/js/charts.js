// A small dependency-free time-series chart drawn as SVG (works offline, follows
// the light/dark theme through CSS variables, no third-party code).
import { formatNumber, formatDate } from "../i18n.js";

const NS = "http://www.w3.org/2000/svg";
const svg = (name, attrs = {}, ...kids) => {
  const el = document.createElementNS(NS, name);
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v);
  el.append(...kids);
  return el;
};

/** "Nice" tick values covering [min, max]. */
export function niceTicks(min, max, count = 5) {
  if (!(max > min)) { const d = Math.abs(min) * 0.05 || 1; min -= d; max += d; }
  const span = max - min;
  const raw = span / Math.max(1, count);
  const mag = 10 ** Math.floor(Math.log10(raw));
  const norm = raw / mag;
  const step = (norm >= 5 ? 10 : norm >= 2 ? 5 : norm >= 1 ? 2 : 1) * mag;
  const ticks = [];
  for (let v = Math.floor(min / step) * step; v <= max + step * 0.5; v += step) ticks.push(+v.toFixed(10));
  return ticks;
}

function timeTicks(t0, t1, count = 5) {
  const span = t1 - t0 || 1;
  const step = span / count;
  const out = [];
  for (let i = 0; i <= count; i++) out.push(t0 + step * i);
  return out;
}

/**
 * Trailing moving average over a time window: every point becomes the mean of the points
 * in the `days` days up to and including it (measurements are irregular, so the window is
 * in time, not in count). Needs at least 3 points to say anything.
 */
export function movingAverage(points, days) {
  const pts = [...points].sort((a, b) => a.t - b.t);
  if (pts.length < 3) return [];
  const span = days * 864e5;
  let from = 0, sum = 0;
  return pts.map((p, i) => {
    sum += p.v;
    while (pts[from].t < p.t - span) sum -= pts[from++].v;
    return { t: p.t, v: sum / (i - from + 1) };
  });
}

/**
 * The part of a sparse series (a reference sampled monthly) that lies in [xMin, xMax], with points
 * interpolated at the edges so the line spans the whole visible width, not just the samples inside.
 */
export function clipSeries(points, xMin, xMax) {
  const pts = [...points].sort((a, b) => a.t - b.t);
  const inside = (p) => (xMin === null || p.t >= xMin) && (xMax === null || p.t <= xMax);
  const out = pts.filter(inside);
  const edge = (t) => {
    if (t === null || pts.length < 2 || t < pts[0].t || t > pts[pts.length - 1].t || out.some((p) => p.t === t)) return;
    const i = pts.findIndex((p, k) => k < pts.length - 1 && p.t <= t && t <= pts[k + 1].t);
    if (i < 0) return;
    const a = pts[i], b = pts[i + 1];
    out.push({ t, v: b.t === a.t ? a.v : a.v + ((b.v - a.v) * (t - a.t)) / (b.t - a.t) });
  };
  edge(xMin); edge(xMax);
  return out.sort((a, b) => a.t - b.t);
}

/**
 * lineChart(container, {series, unit, decimals, height})
 * series: [{label, color, points: [{t, v}], dashed?, dots?, line?}]  (t in ms)
 * A series with `band: {lo: [{t, v}], hi: [{t, v}]}` (same times in both) is a shaded range drawn behind the lines.
 * Returns {destroy}. Redraws when the container is resized.
 */
export function lineChart(container, { series, unit = "", decimals = 1, height = 290, xMin = null, xMax = null }) {
  container.classList.add("chart");
  let tip;
  const draw = () => {
    container.querySelector("svg")?.remove();
    const width = Math.max(260, container.clientWidth || 600);
    const m = { l: 44, r: 12, t: 10, b: 24 };
    // Dashed reference lines and bands are sampled sparsely: they are cut with interpolated edges.
    const visible = series.map((s) => ({ ...s, points: s.dashed ? clipSeries(s.points, xMin, xMax) : s.points.filter((p) => (xMin === null || p.t >= xMin) && (xMax === null || p.t <= xMax)) }));
    const bands = series.filter((s) => s.band).map((s) => ({ ...s, lo: clipSeries(s.band.lo, xMin, xMax), hi: clipSeries(s.band.hi, xMin, xMax) })).filter((b) => b.lo.length > 1 && b.lo.length === b.hi.length);
    const all = [...visible.flatMap((s) => s.points), ...bands.flatMap((b) => [...b.lo, ...b.hi])];
    const root = svg("svg", { viewBox: `0 0 ${width} ${height}`, role: "img" });
    if (all.length === 0) {
      container.append(root);
      return;
    }
    const t0 = xMin ?? Math.min(...all.map((p) => p.t));
    const t1 = xMax ?? Math.max(...all.map((p) => p.t));
    let v0 = Math.min(...all.map((p) => p.v));
    let v1 = Math.max(...all.map((p) => p.v));
    const pad = (v1 - v0) * 0.1 || Math.abs(v0) * 0.02 || 1;
    const yt = niceTicks(v0 - pad, v1 + pad, 4);
    v0 = yt[0]; v1 = yt[yt.length - 1];
    const x = (t) => m.l + ((t - t0) / (t1 - t0 || 1)) * (width - m.l - m.r);
    const y = (v) => height - m.b - ((v - v0) / (v1 - v0 || 1)) * (height - m.t - m.b);

    const grid = svg("g", { class: "grid" });
    const axis = svg("g", { class: "axis" });
    for (const v of yt) {
      grid.append(svg("line", { x1: m.l, x2: width - m.r, y1: y(v), y2: y(v) }));
      axis.append(svg("text", { x: m.l - 6, y: y(v) + 3.5, "text-anchor": "end" }, formatNumber(v, v1 - v0 < 5 ? 1 : 0)));
    }
    const span = t1 - t0;
    const dateOpts = span > 2 * 365 * 864e5 ? { year: "numeric", month: "short" } : span > 60 * 864e5 ? { month: "short", year: "2-digit" } : { day: "numeric", month: "short" };
    let previous = "";
    timeTicks(t0, t1).forEach((tm, i, arr) => {
      const label = formatDate(tm, dateOpts);
      if (label === previous) return; // neighbouring ticks in the same month would repeat it
      previous = label;
      axis.append(svg("text", { x: x(tm), y: height - 6, "text-anchor": i === 0 ? "start" : i === arr.length - 1 ? "end" : "middle" }, label));
    });
    root.append(grid, axis);

    for (const b of bands) {
      const lo = [...b.lo].sort((p, q) => p.t - q.t);
      const hi = [...b.hi].sort((p, q) => q.t - p.t);
      const d = [...lo, ...hi].map((p, i) => `${i ? "L" : "M"}${x(p.t).toFixed(1)},${y(p.v).toFixed(1)}`).join("") + "Z";
      root.append(svg("path", { d, fill: b.color, "fill-opacity": 0.14, stroke: "none" }));
    }

    for (const s of visible) {
      if (s.points.length === 0) continue;
      const pts = [...s.points].sort((a, b) => a.t - b.t);
      if (s.line !== false && pts.length > 1) {
        root.append(svg("path", {
          d: pts.map((p, i) => `${i ? "L" : "M"}${x(p.t).toFixed(1)},${y(p.v).toFixed(1)}`).join(""),
          fill: "none", stroke: s.color, "stroke-width": s.dashed ? 1.5 : 2, "stroke-dasharray": s.dashed ? "5 4" : "none", "stroke-linejoin": "round",
        }));
      }
      if (s.dots !== false && (s.dots || pts.length < 60)) {
        for (const p of pts) root.append(svg("circle", { cx: x(p.t), cy: y(p.v), r: s.dashed ? 0 : 3, fill: s.color }));
      }
    }

    // Hover: the nearest point of any series.
    const marker = svg("circle", { r: 5, fill: "none", "stroke-width": 2, visibility: "hidden" });
    root.append(marker);
    const hit = svg("rect", { x: m.l, y: m.t, width: width - m.l - m.r, height: height - m.t - m.b, fill: "transparent" });
    root.append(hit);
    hit.addEventListener("mousemove", (ev) => {
      const box = root.getBoundingClientRect();
      const px = ((ev.clientX - box.left) / box.width) * width;
      let best = null;
      for (const s of visible) for (const p of s.points) {
        const d = Math.abs(x(p.t) - px);
        if (!best || d < best.d) best = { d, p, s };
      }
      if (!best) return;
      marker.setAttribute("cx", x(best.p.t)); marker.setAttribute("cy", y(best.p.v));
      marker.setAttribute("stroke", best.s.color); marker.setAttribute("visibility", "visible");
      tip ??= Object.assign(document.createElement("div"), { className: "tip" });
      tip.textContent = `${best.s.label}: ${formatNumber(best.p.v, decimals)}${unit ? " " + unit : ""} · ${formatDate(best.p.t)}`;
      tip.style.left = `${(x(best.p.t) / width) * 100}%`;
      tip.style.top = `${(y(best.p.v) / height) * 100}%`;
      container.append(tip);
    });
    hit.addEventListener("mouseleave", () => { marker.setAttribute("visibility", "hidden"); tip?.remove(); });
    container.append(root);
  };
  draw();
  const ro = typeof ResizeObserver === "function" ? new ResizeObserver(() => draw()) : null;
  ro?.observe(container);
  return { destroy: () => ro?.disconnect() };
}

/** A legend line for the series of a chart. */
export function legend(series) {
  const el = document.createElement("div");
  el.className = "legend";
  for (const s of series) {
    const mark = document.createElement("i");
    mark.style.borderTopColor = s.color;
    if (s.dashed) mark.className = "dashed";
    if (s.band) { mark.className = "band"; mark.style.background = s.color; }
    const item = document.createElement("span");
    item.append(mark, s.label);
    el.append(item);
  }
  return el;
}
