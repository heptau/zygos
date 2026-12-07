// Tags and a note on a measurement: the context that explains a jump of weight.
import { t } from "../i18n.js";
import { api } from "./api.js";
import { h, modal, showError, toast, quietFor } from "./ui.js";

let vocabulary = null;

/** The fixed list of tags (cached). */
export async function tagList() {
  vocabulary ??= await api.MeasurementTags();
  return vocabulary;
}

/** Checkboxes for the tags; `get()` returns the ticked ones. */
export async function tagPicker(selected = []) {
  const boxes = (await tagList()).map((id) => ({ id, input: h("input", { type: "checkbox", checked: selected.includes(id) }) }));
  const el = h("div", { class: "tag-picker" }, boxes.map(({ id, input }) => h("label", { class: "tag-choice" }, input, " ", t(`tag.${id}`))));
  return { el, get: () => boxes.filter((b) => b.input.checked).map((b) => b.id) };
}

/** Small chips for a measurement's tags and note (null when there is nothing). */
export function contextChips(m) {
  if (!m.tags?.length && !m.note) return null;
  return h("div", { class: "chips" },
    (m.tags ?? []).map((id) => h("span", { class: "tag" }, t(`tag.${id}`))),
    m.note ? h("span", { class: "muted small", title: m.note }, m.note) : null);
}

/** Dialog to change the tags and the note of a stored measurement; `onDone({tags, note})` gets the saved values. */
export async function editContext(m, onDone) {
  let picker;
  try { picker = await tagPicker(m.tags ?? []); } catch (e) { return showError(e); }
  const note = h("input", { type: "text", value: m.note ?? "" });
  modal({
    title: t("tags.title"),
    body: [h("p", { class: "hint" }, t("tags.hint")), picker.el, h("label", { class: "field" }, t("common.note"), note)],
    actions: [
      { label: t("common.cancel") },
      { label: t("common.save"), kind: "primary", onClick: async () => {
        try {
          const tags = picker.get();
          quietFor(); // the caller shows the result itself; the data:changed event must not redraw the page
          await api.SetMeasurementContext(m.id, tags, note.value);
          toast(t("common.save") + " ✓");
          onDone?.({ tags, note: note.value });
        } catch (e) { showError(e); return false; }
      } },
    ],
  });
}
