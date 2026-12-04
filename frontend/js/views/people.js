import { t, tn, formatDate } from "../../i18n.js";
import { api } from "../api.js";
import { h, clear, num, tag, field, modal, today, numOrNull, showError, toast, confirmDialog } from "../ui.js";
import { state, readOnly, selectPerson } from "../state.js";

export const view = {
  id: "people",
  autoRefresh: false,
  async render(el) {
    const people = await api.People();
    clear(el);
    const rerender = () => view.render(el).catch(showError);
    el.append(h("div", { class: "page-head" }, h("h1", {}, t("person.title")), h("span", { class: "spacer" }),
      readOnly() ? null : h("button", { class: "btn primary", type: "button", onclick: () => personDialog(null, rerender) }, t("person.add"))));
    if (people.length === 0) {
      el.append(h("div", { class: "card empty" }, t("person.none")));
      return;
    }
    if (!people.some((p) => p.id === state.personId)) selectPerson(people[0].id);
    const current = people.find((p) => p.id === state.personId);

    const list = h("div", { class: "stack" }, people.map((p) => h("div", {
      class: "card", style: `cursor:pointer;${p.id === state.personId ? "outline:2px solid var(--accent)" : ""}`, tabindex: 0,
      onclick: () => { selectPerson(p.id); rerender(); },
      onkeydown: (ev) => { if (ev.key === "Enter") { selectPerson(p.id); rerender(); } },
    },
      h("div", { class: "row" }, h("strong", {}, p.name), tag(p.sex === "M" ? t("person.sex.M") : t("person.sex.F")), h("span", { class: "spacer" }),
        readOnly() ? null : h("button", { class: "btn small", type: "button", onclick: (ev) => { ev.stopPropagation(); personDialog(p, rerender); } }, t("common.edit")),
        readOnly() ? null : h("button", { class: "btn small danger", type: "button", onclick: async (ev) => {
          ev.stopPropagation();
          if (!(await confirmDialog(t("person.delete_confirm", { name: p.name }), { danger: true }))) return;
          try { await api.DeletePerson(p.id); rerender(); } catch (e) { showError(e); }
        } }, t("common.delete"))),
      h("div", { class: "muted small" }, `${formatDate(p.birth_date + "T12:00:00")} · ${tn("person.age", Math.floor(p.age_years))} · ${p.slug}`),
      h("div", { class: "muted small" }, `${tn("person.measurements", p.measurements)} · ${t("person.tolerance")}: ${num(p.tolerance_kg)}`))));
    el.append(h("div", { class: "grid cols-2" }, list, await heightCard(current, rerender)));
  },
};

async function heightCard(p, rerender) {
  const heights = await api.Heights(p.id);
  const date = h("input", { type: "date", value: today(), max: today() });
  const cm = h("input", { type: "number", step: "0.1", min: "30", max: "260", placeholder: "cm", required: true });
  const add = async () => {
    const v = numOrNull(cm);
    if (v === null) { cm.focus(); return; }
    try { await api.SaveHeight(p.id, date.value, v); rerender(); } catch (e) { showError(e); }
  };
  const preview = h("span", { class: "muted small" });
  const updatePreview = async () => {
    try {
      const e = await api.HeightOn(p.id, date.value || today());
      preview.textContent = e.ok ? `${num(e.cm)} cm (${t(`height.source.${e.source}`)})` : "";
    } catch { preview.textContent = ""; }
  };
  date.addEventListener("change", updatePreview);
  updatePreview();
  return h("div", { class: "card" },
    h("h2", {}, `${t("height.title")} · ${p.name}`),
    h("div", { class: "row", style: "margin-bottom:10px" }, h("span", { class: "muted" }, t("height.current")), h("strong", {}, p.height_cm === null ? "–" : `${num(p.height_cm)} cm`),
      p.height_source ? tag(t(`height.source.${p.height_source}`), p.height_source === "estimated" ? "warn" : "ok") : null),
    p.height_source === "estimated" ? h("p", { class: "hint" }, t("height.estimated_note")) : null,
    readOnly() ? null : h("div", { class: "row", style: "margin:12px 0" },
      field(t("height.date"), date), field(t("height.cm"), cm),
      h("button", { class: "btn primary", type: "button", style: "align-self:flex-end", onclick: add }, t("height.add"))),
    h("div", { class: "row small", style: "margin-bottom:8px" }, h("span", { class: "muted" }, "≈"), preview),
    heights.length === 0 ? h("div", { class: "empty" }, t("height.none")) :
      h("div", { class: "table-wrap" }, h("table", {}, h("thead", {}, h("tr", {}, h("th", {}, t("common.date")), h("th", { class: "num" }, t("height.cm")), h("th", {}, ""))),
        h("tbody", {}, heights.map((r) => h("tr", {}, h("td", {}, formatDate(r.date + "T12:00:00")), h("td", { class: "num" }, num(r.cm)),
          h("td", {}, readOnly() ? null : h("button", { class: "btn small danger", type: "button", onclick: async () => { try { await api.DeleteHeight(r.id); rerender(); } catch (e) { showError(e); } } }, "×"))))))));
}

function personDialog(p, onDone) {
  const isNew = p === null;
  const name = h("input", { type: "text", value: p?.name ?? "", required: true });
  const slug = h("input", { type: "text", value: p?.slug ?? "", pattern: "[a-z0-9][a-z0-9-]*" });
  let slugTouched = !isNew;
  slug.addEventListener("input", () => { slugTouched = true; });
  name.addEventListener("input", async () => {
    if (slugTouched) return;
    try { slug.value = await api.SuggestSlug(name.value); } catch { /* keep what is there */ }
  });
  const sex = h("select", {}, h("option", { value: "M", selected: p?.sex === "M" }, t("person.sex.M")), h("option", { value: "F", selected: p?.sex === "F" }, t("person.sex.F")));
  const birth = h("input", { type: "date", value: p?.birth_date ?? "", max: today(), required: true });
  const tol = h("input", { type: "number", step: "0.1", min: "0.1", value: p?.tolerance_kg ?? 2.5 });
  modal({
    title: isNew ? t("person.add") : t("person.edit"),
    body: h("div", { class: "form-grid" },
      field(t("person.name"), name), field(t("person.slug"), slug, t("person.slug_hint")), field(t("person.sex"), sex), field(t("person.birth_date"), birth),
      field(t("person.tolerance"), tol, t("person.tolerance_hint"))),
    actions: [
      { label: t("common.cancel") },
      { label: t("common.save"), kind: "primary", onClick: async () => {
        if (!name.value.trim() || !birth.value) { (name.value.trim() ? birth : name).focus(); return false; }
        try {
          const saved = await api.SavePerson({ id: p?.id ?? 0, slug: slug.value || (await api.SuggestSlug(name.value)), name: name.value, sex: sex.value,
            birth_date: birth.value, tolerance_kg: numOrNull(tol) ?? 2.5 });
          selectPerson(saved.id);
          toast(t("common.save") + " ✓");
          onDone();
        } catch (e) { showError(e); return false; }
      } },
    ],
  });
}
