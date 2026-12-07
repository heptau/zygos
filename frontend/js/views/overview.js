import { t, tn, formatDateTime } from "../../i18n.js";
import { api } from "../api.js";
import { h, clear, num, tag, showError, toast, confirmDialog, quietFor, removeAnimated } from "../ui.js";
import { lineChart, legend, movingAverage } from "../charts.js";
import { state, readOnly, selectPerson, selectRange, selectSmoothing, cssVar } from "../state.js";
import { DAY, MIN_SPAN, clampWindow, zoomWindow, presetWindow, extentOf, dateValue, parseDateValue, navigator } from "../timewindow.js";
import { openMeasurementDialog } from "../measurement-dialog.js";
import { contextChips, editContext } from "../tags.js";

const RANGES = [["30d", 30], ["90d", 90], ["1y", 365], ["2y", 730], ["5y", 1825], ["all", null]];
const SMOOTHING = ["line", "7", "14", "30", "90"]; // "line" joins the measurements, a number is the moving average window in days
export const view = {
  id: "overview",
  autoRefresh: true,
  async render(el, arg) {
    const people = await api.People();
    if (people.length === 0) {
      clear(el);
      el.append(h("div", { class: "card empty" }, t("person.none"), h("div", {}, h("a", { href: "#people" }, t("person.add")))));
      return;
    }
    const want = Number(arg) || state.personId;
    const person = people.find((p) => p.id === want) ?? people[0];
    selectPerson(person.id);
    const data = await api.Overview(person.id); // fetch everything first, so the page is never blank while waiting
    const rerender = () => view.render(el, arg).catch(showError);
    const top = el.scrollTop; // redrawing in place keeps the reader where they were
    clear(el);

    el.append(h("div", { class: "page-head" }, h("h1", {}, person.name), h("span", { class: "spacer" }),
      readOnly() ? null : h("button", { class: "btn primary", type: "button", onclick: () => openMeasurementDialog({ personId: person.id, onDone: rerender }) }, t("measurement.add"))));

    if (data.rows.length === 0) {
      el.append(h("div", { class: "card empty" }, t("measurement.none")));
    } else {
      el.append(summary(data));
    }

    chartsSection(el, data, person, rerender);
    el.append(h("div", { class: "card", style: "margin-top:14px" }, h("h2", {}, t("measurement.latest")), table(data, people, rerender)));
    el.append(h("p", { class: "hint" }, t("metric.estimate_note")));
    el.scrollTop = top;
  },
};

function summary(data) {
  const r = data.rows[0];
  const m = r.metrics;
  const cards = [
    metric(t("measurement.weight"), num(r.weight_kg), "kg", r.raw_kg !== r.weight_kg ? `${t("measurement.raw_weight")}: ${num(r.raw_kg, 2)} kg` : ""),
    metric(t("metric.bmi"), num(m.bmi), "", m.bmi_percentile !== null ? `${t("metric.bmi_percentile")}: ${num(m.bmi_percentile, 0)}` : ""),
    metric(t("metric.body_fat"), num(m.body_fat_pct), "%", m.body_fat_kg !== null ? `${num(m.body_fat_kg)} kg` : ""),
    metric(t("metric.muscle"), num(m.muscle_kg), "kg", m.muscle_pct !== null ? `${num(m.muscle_pct)} %` : ""),
    metric(t("metric.water"), num(m.water_pct), "%"),
    metric(t("metric.bmr"), num(m.bmr_kcal, 0), "kcal"),
    metric(t("chart.height"), num(r.height_cm), "cm", heightSub(r, data.person)),
  ];
  return h("div", { class: "card" },
    h("div", { class: "row", style: "margin-bottom:10px" }, h("h2", { style: "margin:0" }, t("measurement.latest")),
      h("span", { class: "muted small" }, `${formatDateTime(r.at)} · ${r.scale_name}`),
      r.height_source === "estimated" ? tag(t("height.estimated_note"), "warn") : null,
      heightStatus(data.person)),
    h("div", { class: "grid cards" }, cards));
}

const isEmpty = (value) => value === "–" || value === "-" || value === num(null); // what a missing value is shown as

function metric(label, value, unit, sub) {
  if (isEmpty(value) && !state.bootstrap.show_empty) return null; // cannot be computed: hidden unless asked for
  return h("div", { class: "metric" }, h("div", { class: "label" }, label),
    h("div", { class: "value" }, value, !isEmpty(value) && unit ? h("span", { class: "unit" }, unit) : null),
    sub ? h("div", { class: "sub" }, sub) : null);
}

// The charts with their controls. The time window `win` lies inside the history of this person (a scale that was not
// used for years leaves no empty stretch) and presets count back from the newest measurement, not from today.
function chartsSection(el, data, person, rerender) {
  const s = data.series;
  const ext = extentOf([...s.weight, ...s.bmi, ...s.body_fat, ...s.muscle].map((p) => p.t));
  const custom = ext && state.range === "custom" && state.view?.personId === person.id;
  if (!custom && state.range === "custom") state.range = "90d"; // the dragged window belonged to another view
  const presetDays = RANGES.find(([id]) => id === state.range)?.[1];
  const win = ext ? (custom ? clampWindow(state.view.from, state.view.to, ext.min, ext.max) : presetWindow(presetDays === undefined ? 90 : presetDays, ext.min, ext.max)) : { from: 0, to: 0 };
  const handles = [];
  let nav = null;
  const customOption = h("option", { value: "custom" });
  const rangeSelect = h("select", { "aria-label": t("chart.range.label"), onchange: (ev) => {
    const id = ev.target.value;
    if (id === "custom") return;
    const w = presetWindow(RANGES.find(([r]) => r === id)[1], ext.min, ext.max);
    setWindow(w.from, w.to, id);
  } }, RANGES.map(([id]) => h("option", { value: id }, t(`chart.range.${id}`))), customOption);
  const fromInput = h("input", { type: "date", "aria-label": t("chart.from") });
  const toInput = h("input", { type: "date", "aria-label": t("chart.to") });

  const sync = () => {
    for (const hd of handles) hd.redraw();
    nav?.update();
    fromInput.value = dateValue(win.from);
    toInput.value = dateValue(win.to);
    customOption.hidden = state.range !== "custom";
    customOption.textContent = tn("chart.range.days", Math.round((win.to - win.from) / DAY)); // a window of one's own is shown by its length
    rangeSelect.value = state.range;
  };
  const setWindow = (from, to, id = "custom") => {
    const w = clampWindow(from, to, ext.min, ext.max);
    win.from = w.from; win.to = w.to;
    state.view = { personId: person.id, ...w };
    state.range = id;
    if (id !== "custom") selectRange(id);
    sync();
  };
  // Smooth move of the whole window (the arrow buttons): a short eased tween.
  let tween = 0;
  const glide = (from, to) => {
    cancelAnimationFrame(tween);
    const f0 = win.from, t0 = win.to, start = performance.now();
    const step = (now) => {
      const k = Math.min(1, (now - start) / 260), e = 1 - (1 - k) ** 3;
      setWindow(f0 + (from - f0) * e, t0 + (to - t0) * e);
      if (k < 1) tween = requestAnimationFrame(step);
    };
    tween = requestAnimationFrame(step);
  };
  const pan = (dt) => setWindow(win.from + dt, win.to + dt);
  const zoom = (factor, center) => { const w = zoomWindow(win, factor, center, ext.min, ext.max); setWindow(w.from, w.to); };
  const shift = (dir) => { const span = win.to - win.from; glide(win.from + dir * span * 0.9, win.to + dir * span * 0.9); };

  const select = (label, value, options, onchange) => h("select", { "aria-label": label, title: label, onchange: (ev) => onchange(ev.target.value) },
    options.map(([id, text]) => h("option", { value: id, selected: String(id) === String(value) }, text)));
  const smoothSelect = select(t("chart.smoothing.label"), state.smoothing, SMOOTHING.map((id) => [id, smoothingLabel(id)]), (v) => { selectSmoothing(v); rerender(); });
  if (!ext) {
    el.append(h("div", { class: "timebar" }, smoothSelect));
    el.append(chartGrid(data, win, handles, null, person));
    return;
  }

  fromInput.addEventListener("change", () => { const v = parseDateValue(fromInput.value); if (v !== null) setWindow(v, Math.max(win.to, v + MIN_SPAN)); else sync(); });
  toInput.addEventListener("change", () => { const v = parseDateValue(toInput.value, true); if (v !== null) setWindow(Math.min(win.from, v - MIN_SPAN), v); else sync(); });
  // One row: chart type on the left, the range in the middle, the dates on the right.
  el.append(h("div", { class: "timebar", title: t("chart.window_hint") },
    h("div", { class: "tb-left" }, smoothSelect),
    h("div", { class: "tb-mid" },
      h("button", { class: "pill icon", type: "button", title: t("chart.prev"), "aria-label": t("chart.prev"), onclick: () => shift(-1) }, "◀"),
      rangeSelect,
      h("button", { class: "pill icon", type: "button", title: t("chart.next"), "aria-label": t("chart.next"), onclick: () => shift(1) }, "▶")),
    h("div", { class: "tb-right date-range" }, fromInput, "–", toInput)));
  const navHost = h("div");
  el.append(navHost);
  el.append(chartGrid(data, win, handles, { pan, zoom, ext }, person));
  nav = navigator(navHost, { points: s.weight.length ? s.weight : s.bmi, extent: ext, get: () => win, set: (from, to) => setWindow(from, to) });
  sync();
}

// Birth to today; without a (valid) birth date the span of the measurements.
function lifeSpan(person, ext) {
  const birth = /^\d{4}-\d{2}-\d{2}/.test(person?.birth_date ?? "") ? Date.parse(person.birth_date.slice(0, 10)) : NaN;
  const now = Date.now();
  const xMin = Number.isFinite(birth) ? birth : (ext?.min ?? null);
  const xMax = Math.max(now, ext?.max ?? 0);
  return xMin === null || xMin >= xMax ? { xMin: ext?.min ?? null, xMax: ext?.max ?? null } : { xMin: Math.min(xMin, ext?.min ?? xMin), xMax };
}

const smoothingLabel = (id) => (id === "line" ? t("chart.smoothing.line") : t(`chart.avg.${id}`));

function chartGrid(data, win, handles, control, person) {
  const s = data.series;
  const ext = control?.ext;
  const avgDays = state.smoothing === "line" ? 0 : Number(state.smoothing);
  // Weight and BMI: the measurements are always dots; the line is either the plain join of them or their moving average (never both).
  const measured = (label, color, points) => {
    const avg = avgDays > 0;
    return [{ label, color, points, line: !avg, dots: true },
      ...(avg ? [{ label: smoothingLabel(state.smoothing), color, points: movingAverage(points, avgDays), dots: false }] : [])];
  };
  const follow = () => ({ xMin: control ? win.from : null, xMax: control ? win.to : null });
  const spec = [
    { title: t("chart.weight"), unit: "kg", series: [...measured(t("chart.weight"), cssVar("--c1"), s.weight),
      { label: t("chart.ideal_weight"), color: cssVar("--ref"), points: s.weight_reference, dashed: true, dots: false },
      { label: t("chart.band"), color: cssVar("--ref"), points: [], band: { lo: s.weight_band_low, hi: s.weight_band_high } }] },
    { title: t("chart.bmi"), unit: "", series: [...measured(t("chart.bmi"), cssVar("--c2"), s.bmi),
      { label: t("chart.ideal_bmi"), color: cssVar("--ref"), points: s.bmi_reference, dashed: true, dots: false },
      { label: t("chart.band"), color: cssVar("--ref"), points: [], band: { lo: s.bmi_band_low, hi: s.bmi_band_high } }] },
    { title: t("chart.body_fat"), unit: "%", series: [{ label: t("chart.body_fat"), color: cssVar("--c3"), points: s.body_fat }] },
    { title: t("chart.muscle"), unit: "kg", series: [{ label: t("chart.muscle"), color: cssVar("--c4"), points: s.muscle }] },
    // The height chart shows the whole life, from birth to today (growth is slow), not the window.
    { title: t("chart.height"), unit: "cm", whole: true, series: [
      { label: t("height.reference"), color: cssVar("--ref"), points: s.height_reference, dashed: true, dots: false },
      { label: t("height.band"), color: cssVar("--ref"), points: [], band: { lo: s.height_band_low, hi: s.height_band_high } },
      { label: t("chart.estimated"), color: cssVar("--c5"), points: s.height_estimated, dots: false },
      { label: t("chart.measured"), color: cssVar("--c5"), points: s.height_measured, line: false, dots: true },
    ] },
  ];
  const grid = h("div", { class: "grid charts-1" });
  for (const c of spec) {
    const box = h("div");
    const has = c.series.some((x) => !x.band && !x.dashed && x.points.length > 0);
    if (!has && !state.bootstrap.show_empty) continue; // nothing to show, and the user did not ask for empty boxes
    grid.append(h("div", { class: "card", }, h("h3", {}, c.title), has ? [box, legend(c.series)] : h("div", { class: "empty" }, t("chart.no_data"))));
    if (!has) continue;
    const range = c.whole ? () => lifeSpan(person, ext) : follow;
    const chart = lineChart(box, { series: c.series, unit: c.unit, decimals: 1, range, onPan: c.whole ? null : control?.pan, onZoom: c.whole ? null : control?.zoom });
    if (control) handles.push(chart);
  }
  return grid;
}

function table(data, people, rerender) {
  // Columns whose value is missing in every row (no impedance, no body composition) are left out, unless the
  // user wants empty things shown; the rest stays compact because the headers may wrap onto two lines.
  const cols = [
    { th: "measurement.measured_at", cell: (r) => formatDateTime(r.at) },
    { th: "measurement.scale", cell: (r) => r.scale_name },
    { th: "measurement.weight", num: true, always: true, cell: (r) => [num(r.weight_kg, 1), r.raw_kg !== r.weight_kg ? h("span", { class: "muted small" }, ` (${num(r.raw_kg, 2)})`) : null] },
    { th: "measurement.impedance", num: true, has: (r) => r.impedance_ohm !== null && r.impedance_ohm !== undefined, cell: (r) => r.impedance_ohm ?? "–" },
    { th: "chart.height", num: true, has: (r) => r.height_cm !== null, cell: (r) => (r.height_cm === null ? "–" : [r.height_source === "estimated" ? "~" : "", num(r.height_cm)]) },
    { th: "metric.bmi", num: true, has: (r) => r.metrics.bmi !== null, cell: (r) => num(r.metrics.bmi) },
    { th: "metric.body_fat", num: true, has: (r) => r.metrics.body_fat_pct !== null, cell: (r) => num(r.metrics.body_fat_pct) },
    { th: "metric.muscle", num: true, has: (r) => r.metrics.muscle_kg !== null, cell: (r) => num(r.metrics.muscle_kg) },
  ].filter((c) => c.always || !c.has || state.bootstrap.show_empty || data.rows.some(c.has));
  const head = [...cols.map((c) => h("th", { class: c.num ? "num" : "" }, t(c.th))), h("th", {}, t("measurement.person")), h("th", {}, t("tags.column")), h("th", {}, "")];
  const rows = data.rows.map((r) => {
    const select = h("select", { "aria-label": t("measurement.person"), onchange: async (ev) => {
      const v = ev.target.value;
      try {
        if (v === "unassign") await api.SetAssignment(r.id, null, "unassigned");
        else if (v === "ignore") await api.SetAssignment(r.id, null, "ignored");
        else await api.SetAssignment(r.id, Number(v), "manual");
        toast(t("common.save") + " ✓");
        rerender();
      } catch (e) { showError(e); rerender(); }
    } },
      people.map((p) => h("option", { value: p.id, selected: p.id === r.person_id }, p.name)),
      h("option", { value: "unassign" }, t("measurement.unassign")),
      h("option", { value: "ignore" }, t("measurement.ignore")));
    const tr = h("tr", {},
      cols.map((c) => h("td", { class: c.num ? "num" : "" }, c.cell(r))),
      h("td", {}, readOnly() ? (people.find((p) => p.id === r.person_id)?.name ?? "") : select, " ", tag(t(`measurement.assignment.${r.status}`), r.status === "auto" ? "info" : "")),
      h("td", {}, contextChips(r), readOnly() ? null : h("button", { class: "btn small", type: "button", title: t("tags.edit"), onclick: () => editContext(r, rerender) }, "✎")),
      h("td", {}, readOnly() ? null : h("button", { class: "btn small danger", type: "button", title: t("measurement.delete"), onclick: async () => {
        if (!(await confirmDialog(t("measurement.delete_confirm"), { danger: true }))) return;
        try {
          quietFor(); // the row just goes away; the page is not redrawn, so the next one can be deleted at once
          await api.DeleteMeasurement(r.id);
          const body = tr.parentElement;
          await removeAnimated(tr);
          if (body && body.children.length === 0) rerender();
        } catch (e) { showError(e); }
      } }, "×")));
    return tr;
  });
  const note = data.total > data.rows.length ? h("p", { class: "hint" }, `${data.rows.length} / ${data.total}`) : null;
  return h("div", {}, h("div", { class: "table-wrap table-wrap-full" }, h("table", { class: "compact" }, h("thead", {}, h("tr", {}, head)), h("tbody", {}, rows))), note);
}

// Under the height: where it comes from and, for a child, where the newest measured height lies on the WHO curve.
function heightSub(row, person) {
  const parts = [];
  if (row.height_source) parts.push(t(`height.source.${row.height_source}`));
  if (row.height_percentile !== null && row.height_percentile !== undefined) {
    parts.push(`${t("metric.height_percentile")}: ${num(row.height_percentile, 0)}`);
  } else if (person.height_record_percentile !== null && person.height_record_percentile !== undefined) {
    parts.push(t("height.record_percentile", { pct: num(person.height_record_percentile, 0), date: person.height_record_date }));
  }
  if (person.height_range_low_cm !== null && person.height_range_low_cm !== undefined) {
    parts.push(t("height.range", { lo: num(person.height_range_low_cm, 0), hi: num(person.height_range_high_cm, 0) }));
  }
  return parts.join(" · ");
}

// Is the newest measured height inside the usual range for the age?
function heightStatus(person) {
  if (!person.height_record_status) return null;
  const el = tag(t(`height.status.${person.height_record_status}`), person.height_record_status === "within" ? "ok" : "warn");
  el.title = t("height.status_detail", { date: person.height_record_date, cm: num(person.height_record_cm), lo: num(person.height_record_low_cm, 0), hi: num(person.height_record_high_cm, 0) });
  return el;
}
