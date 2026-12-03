// The visible time window of the overview charts: pure helpers (tested) and the strip that shows
// the whole history with the window in it, which can be dragged and resized.
export const DAY = 864e5;
/** The window is never narrower than a week. */
export const MIN_SPAN = 7 * DAY;

/** The window [from, to] moved/shrunk so it lies inside [min, max] and is at least `minSpan` wide. */
export function clampWindow(from, to, min, max, minSpan = MIN_SPAN) {
  const full = Math.max(max - min, minSpan);
  const span = Math.min(Math.max(to - from, minSpan), full);
  const start = Math.min(Math.max(from, min), min + full - span);
  return { from: start, to: start + span };
}

/** The window after zooming by `factor` (> 1 widens) around the time `center`. */
export function zoomWindow(w, factor, center, min, max) {
  const span = (w.to - w.from) * factor;
  const frac = w.to === w.from ? 0.5 : (center - w.from) / (w.to - w.from);
  const from = center - frac * span;
  return clampWindow(from, from + span, min, max);
}

/** A preset: the last `days` days of the data (not of today: the history may end long ago); null = everything. */
export function presetWindow(days, min, max) {
  if (days === null) return { from: min, to: max };
  return clampWindow(max - days * DAY, max, min, max);
}

/** The time span of the measurements: [min, max] in ms, at least two days wide. */
export function extentOf(times) {
  if (times.length === 0) return null;
  let min = Infinity, max = -Infinity;
  for (const t of times) { if (t < min) min = t; if (t > max) max = t; }
  if (max - min < 2 * DAY) { min -= DAY; max += DAY; }
  return { min, max };
}

/** yyyy-mm-dd of a local date, for <input type="date">. */
export function dateValue(ms) {
  const d = new Date(ms);
  const p = (n) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

/** Local midnight of a yyyy-mm-dd value (end = the end of that day), or null. */
export function parseDateValue(value, end = false) {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(value || "");
  if (!m) return null;
  const d = new Date(+m[1], +m[2] - 1, +m[3] + (end ? 1 : 0));
  return d.getTime() - (end ? 1 : 0);
}

const NS = "http://www.w3.org/2000/svg";

/**
 * navigator(host, {points, extent, get, set}): a strip with the history (`points` = [{t, v}]) and the visible window
 * as a rectangle: drag the middle to move, the edges to resize. `get()` returns {from, to}, `set(from, to)` applies a change.
 * Returns {update} to redraw after the window changed from elsewhere.
 */
export function navigator(host, { points, extent, get, set }) {
  const H = 46, PAD = 4;
  host.classList.add("navigator");
  const svg = document.createElementNS(NS, "svg");
  svg.setAttribute("preserveAspectRatio", "none");
  host.append(svg);
  const mk = (name, attrs) => { const el = document.createElementNS(NS, name); for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v); return el; };
  const W = () => Math.max(100, host.clientWidth || 600);
  const tx = (t) => ((t - extent.min) / (extent.max - extent.min)) * W();
  const vs = points.map((p) => p.v);
  const lo = Math.min(...vs), hi = Math.max(...vs);
  const ty = (v) => H - PAD - ((v - lo) / (hi - lo || 1)) * (H - 2 * PAD);

  const draw = () => {
    svg.replaceChildren();
    const w = W();
    svg.setAttribute("viewBox", `0 0 ${w} ${H}`);
    svg.setAttribute("height", H);
    const pts = [...points].sort((a, b) => a.t - b.t);
    svg.append(mk("path", { d: pts.map((p, i) => `${i ? "L" : "M"}${tx(p.t).toFixed(1)},${ty(p.v).toFixed(1)}`).join(""), class: "nav-line" }));
    const win = get();
    const a = tx(win.from), b = tx(win.to);
    svg.append(mk("rect", { x: 0, y: 0, width: Math.max(0, a), height: H, class: "nav-dim" }));
    svg.append(mk("rect", { x: b, y: 0, width: Math.max(0, w - b), height: H, class: "nav-dim" }));
    svg.append(mk("rect", { x: a, y: 0.5, width: Math.max(2, b - a), height: H - 1, class: "nav-win" }));
    svg.append(mk("rect", { x: a - 3, y: 0, width: 6, height: H, class: "nav-handle", "data-grip": "from" }));
    svg.append(mk("rect", { x: b - 3, y: 0, width: 6, height: H, class: "nav-handle", "data-grip": "to" }));
  };

  let drag = null;
  host.addEventListener("pointerdown", (ev) => {
    if (ev.button !== 0) return;
    const box = host.getBoundingClientRect();
    const t = extent.min + ((ev.clientX - box.left) / box.width) * (extent.max - extent.min);
    const win = { ...get() };
    const grip = ev.target.dataset?.grip;
    const slack = ((extent.max - extent.min) * 8) / box.width; // 8 px of tolerance around an edge
    let mode = grip || null;
    if (!mode && t >= win.from && t <= win.to) mode = "move";
    if (!mode && Math.abs(t - win.from) < slack) mode = "from";
    if (!mode && Math.abs(t - win.to) < slack) mode = "to";
    if (!mode) { // a click outside: centre the window there
      const span = win.to - win.from;
      set(t - span / 2, t + span / 2);
      mode = "move";
    }
    drag = { mode, x: ev.clientX, win: { ...get() } }; // a copy: get() returns the live window, which every move changes
    host.setPointerCapture?.(ev.pointerId);
    ev.preventDefault();
  });
  host.addEventListener("pointermove", (ev) => {
    if (!drag) return;
    const box = host.getBoundingClientRect();
    const dt = ((ev.clientX - drag.x) / box.width) * (extent.max - extent.min);
    const { from, to } = drag.win;
    if (drag.mode === "move") set(from + dt, to + dt);
    else if (drag.mode === "from") set(Math.min(from + dt, to - MIN_SPAN), to);
    else set(from, Math.max(to + dt, from + MIN_SPAN));
  });
  const end = () => { drag = null; };
  host.addEventListener("pointerup", end);
  host.addEventListener("pointercancel", end);
  const ro = typeof ResizeObserver === "function" ? new ResizeObserver(draw) : null;
  ro?.observe(host);
  draw();
  return { update: draw, destroy: () => ro?.disconnect() };
}
