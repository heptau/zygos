import { t, formatDateTime } from "../../i18n.js";
import { api } from "../api.js";
import { h, clear, num, tag, showError, toast, confirmDialog, quietFor, removeAnimated } from "../ui.js";
import { lineChart, legend, movingAverage } from "../charts.js";
import { state, selectPerson, selectRange, selectSmoothing, cssVar } from "../state.js";
import { openMeasurementDialog } from "../measurement-dialog.js";
import { contextChips, editContext } from "../tags.js";

const RANGES = [["30d", 30], ["90d", 90], ["1y", 365], ["all", null]];
// The moving average window follows the visible range: a week for a month, longer for longer views.
const AVERAGE_DAYS = { "30d": 7, "90d": 14, "1y": 30, all: 30 };

export const view = {
  id: "overview",
  autoRefresh: true,
  async render(el, arg) {
    const people = await api.People();
    clear(el);
    if (people.length === 0) {
      el.append(h("div", { class: "card empty" }, t("person.none"), h("div", {}, h("a", { href: "#people" }, t("person.add")))));
      return;
    }
    const want = Number(arg) || state.personId;
    const person = people.find((p) => p.id === want) ?? people[0];
    selectPerson(person.id);
    const data = await api.Overview(person.id);
    const rerender = () => view.render(el, arg).catch(showError);

    el.append(h("div", { class: "page-head" }, h("h1", {}, person.name), h("span", { class: "spacer" }),
      h("button", { class: "btn primary", type: "button", onclick: () => openMeasurementDialog({ personId: person.id, onDone: rerender }) }, t("measurement.add"))));

    if (data.rows.length === 0) {
      el.append(h("div", { class: "card empty" }, t("measurement.none")));
    } else {
      el.append(summary(data));
    }

    const rangeBar = h("div", { class: "pill-row" }, RANGES.map(([id]) =>
      h("button", { class: `pill ${state.range === id ? "active" : ""}`, type: "button", onclick: () => { selectRange(id); rerender(); } }, t(`chart.range.${id}`))));
    // Left: what the weight and BMI lines show; right: the time range.
    const avgDays = AVERAGE_DAYS[state.range] ?? 14;
    const smoothBar = h("div", { class: "pill-row" }, [["line", t("chart.smoothing.line")], ["average", t("chart.moving_average", { days: avgDays })]].map(([id, label]) =>
      h("button", { class: `pill ${state.smoothing === id ? "active" : ""}`, type: "button", onclick: () => { selectSmoothing(id); rerender(); } }, label)));
    el.append(h("div", { class: "row", style: "margin:16px 0 10px" }, smoothBar, h("span", { class: "spacer" }), rangeBar));
    el.append(charts(data));
    el.append(h("div", { class: "card", style: "margin-top:14px" }, h("h2", {}, t("measurement.latest")), table(data, people, rerender)));
    el.append(h("p", { class: "hint" }, t("metric.estimate_note")));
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

function charts(data) {
  const s = data.series;
  const days = RANGES.find(([id]) => id === state.range)?.[1];
  const xMin = days ? Date.now() - days * 864e5 : null;
  const avgDays = AVERAGE_DAYS[state.range] ?? 14;
  // Weight and BMI: the measurements are always dots; the line is either the plain join of them or their moving average (never both).
  const measured = (label, color, points) => {
    const avg = state.smoothing === "average";
    return [{ label, color, points, line: !avg, dots: true },
      ...(avg ? [{ label: t("chart.moving_average", { days: avgDays }), color, points: movingAverage(points, avgDays), dots: false }] : [])];
  };
  const spec = [
    { title: t("chart.weight"), unit: "kg", series: [...measured(t("chart.weight"), cssVar("--c1"), s.weight),
      { label: t("chart.ideal_weight"), color: cssVar("--ref"), points: s.weight_reference, dashed: true, dots: false },
      { label: t("chart.band"), color: cssVar("--ref"), points: [], band: { lo: s.weight_band_low, hi: s.weight_band_high } }], xMin },
    { title: t("chart.bmi"), unit: "", series: [...measured(t("chart.bmi"), cssVar("--c2"), s.bmi),
      { label: t("chart.ideal_bmi"), color: cssVar("--ref"), points: s.bmi_reference, dashed: true, dots: false },
      { label: t("chart.band"), color: cssVar("--ref"), points: [], band: { lo: s.bmi_band_low, hi: s.bmi_band_high } }], xMin },
    { title: t("chart.body_fat"), unit: "%", series: [{ label: t("chart.body_fat"), color: cssVar("--c3"), points: s.body_fat }], xMin },
    { title: t("chart.muscle"), unit: "kg", series: [{ label: t("chart.muscle"), color: cssVar("--c4"), points: s.muscle }], xMin },
    { title: t("chart.height"), unit: "cm", wide: true, series: [
      { label: t("height.reference"), color: cssVar("--ref"), points: s.height_reference, dashed: true, dots: false },
      { label: t("height.band"), color: cssVar("--ref"), points: [], band: { lo: s.height_band_low, hi: s.height_band_high } },
      { label: t("chart.estimated"), color: cssVar("--c5"), points: s.height_estimated, dots: false },
      { label: t("chart.measured"), color: cssVar("--c5"), points: s.height_measured, line: false, dots: true },
    ] },
  ];
  const grid = h("div", { class: "grid cols-2" });
  for (const c of spec) {
    const box = h("div");
    const has = c.series.some((x) => x.points.some((p) => c.xMin === null || c.xMin === undefined || p.t >= c.xMin));
    if (!has && !state.bootstrap.show_empty) continue; // nothing to show, and the user did not ask for empty boxes
    grid.append(h("div", { class: "card", style: c.wide ? "grid-column: 1 / -1" : "" }, h("h3", {}, c.title), has ? [box, legend(c.series)] : h("div", { class: "empty" }, t("chart.no_data"))));
    if (has) lineChart(box, { series: c.series, unit: c.unit, decimals: c.unit === "kg" || c.unit === "cm" || c.unit === "%" ? 1 : 1, xMin: c.xMin ?? null });
  }
  return grid;
}

function table(data, people, rerender) {
  const head = ["measurement.measured_at", "measurement.scale", "measurement.weight", "measurement.impedance", "chart.height", "metric.bmi", "metric.body_fat", "metric.muscle", "measurement.person", "tags.column", ""];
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
      h("td", {}, formatDateTime(r.at)),
      h("td", {}, r.scale_name),
      h("td", { class: "num" }, num(r.weight_kg, 1), r.raw_kg !== r.weight_kg ? h("span", { class: "muted small" }, ` (${num(r.raw_kg, 2)})`) : null),
      h("td", { class: "num" }, r.impedance_ohm ?? "–"),
      h("td", { class: "num" }, r.height_cm === null ? "–" : [r.height_source === "estimated" ? "~" : "", num(r.height_cm)]),
      h("td", { class: "num" }, num(r.metrics.bmi)),
      h("td", { class: "num" }, num(r.metrics.body_fat_pct)),
      h("td", { class: "num" }, num(r.metrics.muscle_kg)),
      h("td", {}, select, " ", tag(t(`measurement.assignment.${r.status}`), r.status === "auto" ? "info" : "")),
      h("td", {}, contextChips(r), h("button", { class: "btn small", type: "button", title: t("tags.edit"), onclick: () => editContext(r, rerender) }, "✎")),
      h("td", {}, h("button", { class: "btn small danger", type: "button", title: t("measurement.delete"), onclick: async () => {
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
  return h("div", {}, h("div", { class: "table-wrap" }, h("table", {}, h("thead", {}, h("tr", {}, head.map((k, i) => h("th", { class: i >= 2 && i <= 7 ? "num" : "" }, k ? t(k) : "")))), h("tbody", {}, rows))), note);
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
