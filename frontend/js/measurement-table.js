// The table of measurements of one person: filters, paging, and the actions on a row.
import { t, formatDateTime } from "../i18n.js";
import { api } from "./api.js";
import { h, num, tag, showError, toast, confirmDialog, quietFor, removeAnimated } from "./ui.js";
import { state, readOnly } from "./state.js";
import { contextChips, editContext, tagList } from "./tags.js";

const PAGE_SIZE = 50;
const PERIODS = [["all", null], ["30d", 30], ["90d", 90], ["1y", 365]];
const DAY_MS = 86400000;

// What the filters were set to, kept while the page is redrawn (and per person).
const selected = new Set(); // ids of the ticked rows (bulk actions)
const view = { personId: null, period: "all", tag: "", status: "", page: 0 };

// Which columns exist: those that are empty in every row are left out unless the user wants empty things shown.
function columns(rows) {
  return [
    { th: "measurement.measured_at", cell: (r) => formatDateTime(r.at) },
    { th: "measurement.scale", cell: (r) => r.scale_name },
    { th: "measurement.weight", num: true, always: true, cell: (r) => [num(r.weight_kg, 1), r.raw_kg !== r.weight_kg ? h("span", { class: "muted small" }, ` (${num(r.raw_kg, 2)})`) : null] },
    { th: "measurement.impedance", num: true, has: (r) => r.impedance_ohm !== null && r.impedance_ohm !== undefined, cell: (r) => r.impedance_ohm ?? "–" },
    { th: "chart.height", num: true, has: (r) => r.height_cm !== null, cell: (r) => (r.height_cm === null ? "–" : [r.height_source === "estimated" ? "~" : "", num(r.height_cm)]) },
    { th: "metric.bmi", num: true, has: (r) => r.metrics.bmi !== null, cell: (r) => num(r.metrics.bmi) },
    { th: "metric.body_fat", num: true, has: (r) => r.metrics.body_fat_pct !== null, cell: (r) => num(r.metrics.body_fat_pct) },
    { th: "metric.muscle", num: true, has: (r) => r.metrics.muscle_kg !== null, cell: (r) => num(r.metrics.muscle_kg) },
  ].filter((c) => c.always || !c.has || state.bootstrap.show_empty || rows.some(c.has));
}

/** Builds the table with its filter bar. `data` is the Overview, `rerender` redraws the whole page. */
export function measurementTable(data, people, rerender) {
  const personId = data.person.id;
  if (view.personId !== personId) { Object.assign(view, { personId, period: "all", tag: "", status: "", page: 0 }); selected.clear(); }
  const all = data.rows; // newest first
  const usedTagIds = () => [...new Set(all.flatMap((r) => r.tags ?? []))].sort();
  const newest = all.length ? Date.parse(all[0].at) : 0;

  const matching = () => {
    const days = PERIODS.find(([id]) => id === view.period)?.[1];
    return all.filter((r) =>
      (days === null || days === undefined || Date.parse(r.at) >= newest - days * DAY_MS) &&
      (view.tag === "" || (r.tags ?? []).includes(view.tag)) &&
      (view.status === "" || r.status === view.status));
  };

  let tagIds = [];
  tagList().then((ids) => { tagIds = ids; if (selected.size) draw(); }).catch(() => {});
  const body = h("div", {});
  const draw = () => {
    if (view.tag !== "" && !usedTagIds().includes(view.tag)) view.tag = ""; // its last measurement lost the tag
    const rows = matching();
    const pages = Math.max(1, Math.ceil(rows.length / PAGE_SIZE));
    view.page = Math.min(view.page, pages - 1);
    const slice = rows.slice(view.page * PAGE_SIZE, (view.page + 1) * PAGE_SIZE);
    body.replaceChildren(filterBar(rows.length), bulkBar(), rows.length === 0 ? h("p", { class: "hint" }, t("table.none_match")) : grid(slice), pager(rows.length, pages));
  };
  const change = (fn) => { fn(); view.page = 0; draw(); };

  const select = (value, options, onchange, label) => h("select", { "aria-label": label, onchange: (ev) => change(() => onchange(ev.target.value)) },
    options.map(([v, text]) => h("option", { value: v, selected: v === value }, text)));

  function filterBar(count) {
    const usedTags = usedTagIds();
    if (all.length <= 10 && usedTags.length === 0) return null; // a short list needs no filters
    const filtered = view.period !== "all" || view.tag !== "" || view.status !== "";
    return h("div", { class: "row table-filters" },
      select(view.period, PERIODS.map(([id]) => [id, t(`table.period.${id}`)]), (v) => { view.period = v; }, t("table.filter.period")),
      usedTags.length === 0 ? null : select(view.tag, [["", t("table.filter.any_tag")], ...usedTags.map((id) => [id, t(`tag.${id}`)])], (v) => { view.tag = v; }, t("table.filter.tag")),
      select(view.status, [["", t("table.filter.any_status")], ["auto", t("measurement.assignment.auto")], ["manual", t("measurement.assignment.manual")]], (v) => { view.status = v; }, t("table.filter.status")),
      filtered ? h("button", { class: "btn small link", type: "button", onclick: () => change(() => Object.assign(view, { period: "all", tag: "", status: "" })) }, t("table.reset")) : null,
      h("span", { class: "spacer" }),
      h("span", { class: "muted small" }, filtered ? `${count} / ${all.length}` : ""));
  }

  // Actions on the ticked rows. They run one after another and the page is redrawn once at the end.
  async function bulk(label, action) {
    const ids = [...selected].filter((id) => all.some((r) => r.id === id));
    quietFor(60000);
    let failed = 0;
    for (const id of ids) {
      try { await action(all.find((r) => r.id === id)); } catch (e) { failed++; if (failed === 1) showError(e); }
    }
    quietFor(0);
    selected.clear();
    toast(`${label}: ${t("table.bulk.done", { n: ids.length - failed })}`, failed ? "error" : undefined);
    rerender();
  }

  function bulkBar() {
    if (readOnly() || selected.size === 0) return null;
    const assign = h("select", { "aria-label": t("table.bulk.assign"), onchange: (ev) => {
      const v = ev.target.value;
      ev.target.value = "";
      if (v === "") return;
      bulk(t("table.bulk.assign"), (r) => v === "unassign" ? api.SetAssignment(r.id, null, "unassigned") : v === "ignore" ? api.SetAssignment(r.id, null, "ignored") : api.SetAssignment(r.id, Number(v), "manual"));
    } },
      h("option", { value: "" }, t("table.bulk.assign")),
      people.map((p) => h("option", { value: p.id }, p.name)),
      h("option", { value: "unassign" }, t("measurement.unassign")),
      h("option", { value: "ignore" }, t("measurement.ignore")));
    const tagSelect = h("select", { "aria-label": t("table.bulk.add_tag"), onchange: (ev) => {
      const id = ev.target.value;
      ev.target.value = "";
      if (id === "") return;
      bulk(t("table.bulk.add_tag"), (r) => (r.tags ?? []).includes(id) ? null : api.SetMeasurementContext(r.id, [...(r.tags ?? []), id], r.note ?? ""));
    } }, h("option", { value: "" }, t("table.bulk.add_tag")), tagIds.map((id) => h("option", { value: id }, t(`tag.${id}`))));
    return h("div", { class: "row bulk-bar" },
      h("strong", {}, t("table.bulk.selected", { n: selected.size })), assign, tagSelect,
      h("button", { class: "btn small danger", type: "button", onclick: async () => {
        if (!(await confirmDialog(t("table.bulk.delete_confirm", { n: selected.size }), { danger: true }))) return;
        bulk(t("common.delete"), (r) => api.DeleteMeasurement(r.id));
      } }, t("common.delete")),
      h("button", { class: "btn small link", type: "button", onclick: () => { selected.clear(); draw(); } }, t("table.bulk.clear")));
  }

  function pager(count, pages) {
    if (pages <= 1) return null;
    const go = (d) => { view.page = Math.max(0, Math.min(pages - 1, view.page + d)); draw(); };
    return h("div", { class: "row pager" },
      h("button", { class: "btn small", type: "button", disabled: view.page === 0, onclick: () => go(-1) }, "‹ " + t("table.prev")),
      h("span", { class: "muted small" }, t("table.page", { page: view.page + 1, pages, count })),
      h("button", { class: "btn small", type: "button", disabled: view.page >= pages - 1, onclick: () => go(1) }, t("table.next") + " ›"));
  }

  function grid(rows) {
    const cols = columns(all);
    const check = (on) => h("input", { type: "checkbox", checked: on, "aria-label": t("table.select_all") });
    const allOn = rows.length > 0 && rows.every((r) => selected.has(r.id));
    const master = check(allOn);
    master.addEventListener("change", () => { for (const r of rows) master.checked ? selected.add(r.id) : selected.delete(r.id); draw(); });
    const head = [readOnly() ? null : h("th", { class: "check" }, master), ...cols.map((c) => h("th", { class: c.num ? "num" : "" }, t(c.th))), h("th", {}, t("measurement.person")), h("th", {}, t("tags.column")), h("th", {}, "")];
    const trs = rows.map((r) => rowOf(r, cols));
    return h("div", { class: "table-wrap table-wrap-full" }, h("table", { class: "compact" }, h("thead", {}, h("tr", {}, head)), h("tbody", {}, trs)));
  }

  function rowOf(r, cols) {
    const person = h("select", { "aria-label": t("measurement.person"), onchange: async (ev) => {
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
    const box = h("input", { type: "checkbox", checked: selected.has(r.id), "aria-label": t("table.select_row") });
    box.addEventListener("change", () => { box.checked ? selected.add(r.id) : selected.delete(r.id); draw(); });
    const tr = h("tr", { class: selected.has(r.id) ? "selected" : "" },
      readOnly() ? null : h("td", { class: "check" }, box),
      cols.map((c) => h("td", { class: c.num ? "num" : "", dataset: { label: t(c.th) } }, c.cell(r))),
      h("td", { dataset: { label: t("measurement.person") } }, readOnly() ? (people.find((p) => p.id === r.person_id)?.name ?? "") : person, " ", tag(t(`measurement.assignment.${r.status}`), r.status === "auto" ? "info" : "")),
      h("td", { dataset: { label: t("tags.column") } }, contextChips(r), readOnly() ? null : h("button", { class: "btn small", type: "button", title: t("tags.edit"), onclick: () => editContext(r, (upd) => { r.tags = upd.tags; r.note = upd.note; draw(); }) }, "✎")),
      h("td", { class: "actions" }, readOnly() ? null : h("button", { class: "btn small danger", type: "button", title: t("measurement.delete"), onclick: async () => {
        if (!(await confirmDialog(t("measurement.delete_confirm"), { danger: true }))) return;
        try {
          quietFor(); // the row just goes away; the page is not redrawn, so the next one can be deleted at once
          await api.DeleteMeasurement(r.id);
          const i = all.indexOf(r);
          if (i >= 0) all.splice(i, 1);
          data.total = Math.max(0, data.total - 1);
          const rows = tr.parentElement;
          await removeAnimated(tr);
          if (rows && rows.children.length === 0) rerender();
        } catch (e) { showError(e); }
      } }, "×")));
    return tr;
  }

  draw();
  const note = data.total > all.length ? h("p", { class: "hint" }, `${all.length} / ${data.total}`) : null;
  return h("div", {}, body, note);
}
