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
 * lineChart(container, {series, unit, decimals, height, range, onPan, onZoom})
 * series: [{label, color, points: [{t, v}], dashed?, dots?, line?}]  (t in ms)
 * A series with `band: {lo: [{t, v}], hi: [{t, v}]}` (same times in both) is a shaded range drawn behind the lines.
 * range: () => ({xMin, xMax}) is the visible time window, asked again on every redraw (null = the span of the measured series).
 * Lines are drawn clipped to the plot, so panning lets them slide in from the edge; the y axis follows what is visible.
 * Dragging calls onPan(dtMs); ctrl/cmd + wheel (or a trackpad pinch) calls onZoom(factor, centerT); a horizontal wheel pans.
 * Returns {destroy, redraw}. Redraws when the container is resized.
 */
export function lineChart(container, { series, unit = "", decimals = 1, height = 340, range = () => ({ xMin: null, xMax: null }), onPan = null, onZoom = null }) {
  container.classList.add("chart");
  const m = { l: 44, r: 12, t: 10, b: 24 };
  const clipId = `clip${Math.random().toString(36).slice(2, 9)}`;
  let tip;
  let cur = null; // geometry of the last draw, for the pointer handlers
  const inWin = (xMin, xMax) => (p) => (xMin === null || p.t >= xMin) && (xMax === null || p.t <= xMax);

  const draw = () => {
    container.querySelector("svg")?.remove();
    const { xMin, xMax } = range();
    const width = Math.max(260, container.clientWidth || 600);
    const root = svg("svg", { viewBox: `0 0 ${width} ${height}`, role: "img" });
    cur = null;
    const bands = series.filter((s) => s.band && s.band.lo.length > 1 && s.band.lo.length === s.band.hi.length);
    const measured = series.filter((s) => !s.band && !s.dashed).flatMap((s) => s.points);
    if (measured.length === 0 && (xMin === null || xMax === null)) {
      container.append(root);
      return;
    }
    // Without an explicit window the chart spans the measurements only: a reference curve that starts
    // at birth must not stretch the axis over years without data.
    const t0 = xMin ?? Math.min(...measured.map((p) => p.t));
    const t1 = xMax ?? Math.max(...measured.map((p) => p.t));
    const inside = inWin(t0, t1);
    // Sparse series (references, bands) are interpolated at the edges so they span the whole window.
    const visible = series.map((s) => ({ ...s, points: s.dashed ? clipSeries(s.points, t0, t1) : s.points.filter(inside) }));
    let all = [...visible.flatMap((s) => s.points), ...bands.flatMap((b) => [...clipSeries(b.band.lo, t0, t1), ...clipSeries(b.band.hi, t0, t1)])];
    if (all.length === 0) all = series.filter((s) => !s.dashed && !s.band).flatMap((s) => s.points); // a gap: keep the axis of the data
    if (all.length === 0) {
      container.append(root);
      return;
    }
    let v0 = Math.min(...all.map((p) => p.v));
    let v1 = Math.max(...all.map((p) => p.v));
    const pad = (v1 - v0) * 0.1 || Math.abs(v0) * 0.02 || 1;
    const yt = niceTicks(v0 - pad, v1 + pad, 9);
    v0 = yt[0]; v1 = yt[yt.length - 1];
    const x = (t) => m.l + ((t - t0) / (t1 - t0 || 1)) * (width - m.l - m.r);
    const y = (v) => height - m.b - ((v - v0) / (v1 - v0 || 1)) * (height - m.t - m.b);

    const tickStep = yt.length > 1 ? yt[1] - yt[0] : 1;
    const tickDecimals = tickStep >= 1 ? 0 : tickStep >= 0.1 ? 1 : 2;
    const grid = svg("g", { class: "grid" });
    const axis = svg("g", { class: "axis" });
    for (const v of yt) {
      grid.append(svg("line", { x1: m.l, x2: width - m.r, y1: y(v), y2: y(v) }));
      axis.append(svg("text", { x: m.l - 6, y: y(v) + 3.5, "text-anchor": "end" }, formatNumber(v, tickDecimals)));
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

    // Everything below is clipped to the plot (a little wider so the dots on the edge are whole).
    root.append(svg("defs", {}, svg("clipPath", { id: clipId }, svg("rect", { x: m.l - 6, y: 0, width: width - m.l - m.r + 12, height }))));
    const plot = svg("g", { "clip-path": `url(#${clipId})` });
    root.append(plot);

    for (const b of bands) {
      const lo = [...b.band.lo].sort((p, q) => p.t - q.t);
      const hi = [...b.band.hi].sort((p, q) => q.t - p.t);
      const d = [...lo, ...hi].map((p, i) => `${i ? "L" : "M"}${x(p.t).toFixed(1)},${y(p.v).toFixed(1)}`).join("") + "Z";
      plot.append(svg("path", { d, fill: b.color, "fill-opacity": 0.14, stroke: "none" }));
    }

    for (const s of series) {
      if (s.band || s.points.length === 0) continue;
      const pts = [...s.points].sort((a, b) => a.t - b.t);
      if (s.line !== false && pts.length > 1) {
        plot.append(svg("path", {
          d: pts.map((p, i) => `${i ? "L" : "M"}${x(p.t).toFixed(1)},${y(p.v).toFixed(1)}`).join(""),
          fill: "none", stroke: s.color, "stroke-width": s.dashed ? 1.5 : 2, "stroke-dasharray": s.dashed ? "5 4" : "none", "stroke-linejoin": "round",
        }));
      }
      const shown = pts.filter(inside);
      if (!s.dashed && s.dots !== false && (s.dots || shown.length < 60)) {
        for (const p of shown) plot.append(svg("circle", { cx: x(p.t), cy: y(p.v), r: 3, fill: s.color }));
      }
    }

    const marker = svg("circle", { r: 5, fill: "none", "stroke-width": 2, visibility: "hidden" });
    root.append(marker);
    container.append(root);
    cur = { x, y, width, t0, t1, visible, marker, root };
  };

  // Pointer: hover shows the nearest point, dragging pans, the wheel pans or zooms.
  let drag = null;
  const px = (ev) => {
    const box = container.getBoundingClientRect();
    return { box, px: ((ev.clientX - box.left) / box.width) * (cur?.width ?? 1) };
  };
  const hideHover = () => { cur?.marker.setAttribute("visibility", "hidden"); tip?.remove(); };
  container.addEventListener("pointerdown", (ev) => {
    if (!cur || !onPan || ev.button !== 0) return;
    const p = px(ev);
    if (p.px < m.l || p.px > cur.width - m.r) return;
    drag = { lastX: ev.clientX, id: ev.pointerId };
    container.setPointerCapture?.(ev.pointerId);
    container.classList.add("dragging");
    hideHover();
  });
  container.addEventListener("pointermove", (ev) => {
    if (!cur) return;
    if (drag) {
      const box = container.getBoundingClientRect();
      const plotPx = ((cur.width - m.l - m.r) / cur.width) * box.width;
      onPan(-((ev.clientX - drag.lastX) / plotPx) * (cur.t1 - cur.t0));
      drag.lastX = ev.clientX;
      return;
    }
    const p = px(ev);
    if (p.px < m.l || p.px > cur.width - m.r) { hideHover(); return; }
    let best = null;
    for (const s of cur.visible) for (const q of s.points) {
      const d = Math.abs(cur.x(q.t) - p.px);
      if (!best || d < best.d) best = { d, p: q, s };
    }
    if (!best || (best.s.dashed)) { hideHover(); return; }
    cur.marker.setAttribute("cx", cur.x(best.p.t)); cur.marker.setAttribute("cy", cur.y(best.p.v));
    cur.marker.setAttribute("stroke", best.s.color); cur.marker.setAttribute("visibility", "visible");
    tip ??= Object.assign(document.createElement("div"), { className: "tip" });
    tip.textContent = `${best.s.label}: ${formatNumber(best.p.v, decimals)}${unit ? " " + unit : ""} · ${formatDate(best.p.t)}`;
    tip.style.left = `${(cur.x(best.p.t) / cur.width) * 100}%`;
    tip.style.top = `${(cur.y(best.p.v) / height) * 100}%`;
    container.append(tip);
  });
  const endDrag = () => { drag = null; container.classList.remove("dragging"); };
  container.addEventListener("pointerup", endDrag);
  container.addEventListener("pointercancel", endDrag);
  container.addEventListener("pointerleave", () => { if (!drag) hideHover(); });
  container.addEventListener("wheel", (ev) => {
    if (!cur) return;
    // Wheel deltas come in pixels (trackpads, many small events with inertia), lines or pages (mice): bring them to pixels.
    const unit = ev.deltaMode === 1 ? 16 : ev.deltaMode === 2 ? 400 : 1;
    if ((ev.ctrlKey || ev.metaKey) && onZoom) {
      ev.preventDefault();
      const p = px(ev);
      const frac = Math.min(1, Math.max(0, (p.px - m.l) / (cur.width - m.l - m.r)));
      // A pinch sends ctrl + small deltas, a mouse wheel one notch of ~100: either way a gentle, capped step per event.
      const step = Math.max(-25, Math.min(25, ev.deltaY * unit));
      onZoom(Math.exp(step * 0.004), cur.t0 + frac * (cur.t1 - cur.t0));
    } else if (onPan && (Math.abs(ev.deltaX) > Math.abs(ev.deltaY) || ev.shiftKey)) {
      ev.preventDefault();
      const d = (Math.abs(ev.deltaX) > Math.abs(ev.deltaY) ? ev.deltaX : ev.deltaY) * unit;
      // The same scale as dragging: the chart moves by as many pixels as the gesture.
      const box = container.getBoundingClientRect();
      const plotPx = ((cur.width - m.l - m.r) / cur.width) * box.width;
      onPan((Math.max(-60, Math.min(60, d)) / plotPx) * (cur.t1 - cur.t0));
    }
  }, { passive: false });

  draw();
  const ro = typeof ResizeObserver === "function" ? new ResizeObserver(() => draw()) : null;
  ro?.observe(container);
  return { destroy: () => ro?.disconnect(), redraw: draw };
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
