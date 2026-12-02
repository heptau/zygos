// The dialog for adding a measurement by hand or for testing without a scale.
import { t } from "../i18n.js";
import { api } from "./api.js";
import { tagPicker } from "./tags.js";
import { h, modal, field, nowLocal, numOrNull, intOrNull, showError, toast } from "./ui.js";

export async function openMeasurementDialog({ personId = null, onDone } = {}) {
  let people, scales;
  try {
    [people, scales] = await Promise.all([api.People(), api.Scales()]);
  } catch (e) { return showError(e); }

  const person = h("select", {},
    h("option", { value: "" }, t("measurement.test.auto")),
    people.map((p) => h("option", { value: p.id, selected: p.id === personId }, p.name)));
  const scaleOptions = (list) => [
    h("option", { value: "" }, t("common.none")),
    list.filter((s) => s.status !== "ignored").map((s) => h("option", { value: s.id }, s.name)),
  ];
  const scale = h("select", {}, scaleOptions(scales));
  const when = h("input", { type: "datetime-local", value: nowLocal() });
  const weight = h("input", { type: "number", step: "0.05", min: "1", max: "700", required: true, placeholder: "kg" });
  const impedance = h("input", { type: "number", step: "1", min: "1", max: "3000", placeholder: "Ω" });
  const heart = h("input", { type: "number", step: "1", min: "20", max: "250", placeholder: "bpm" });
  const note = h("input", { type: "text" });
  const picker = await tagPicker();
  const addScale = h("button", { class: "btn small", type: "button", onclick: async () => {
    const name = window.prompt(t("scale.name"));
    if (!name) return;
    try {
      const s = await api.AddManualScale(name);
      scale.replaceChildren(...scaleOptions(await api.Scales()));
      scale.value = String(s.id);
    } catch (e) { showError(e); }
  } }, t("common.add") + " " + t("measurement.scale").toLowerCase());

  modal({
    title: t("measurement.test.title"),
    body: [
      h("p", { class: "hint" }, t("measurement.test.hint")),
      h("div", { class: "form-grid" },
        field(t("measurement.person"), person),
        field(t("measurement.scale"), h("div", { class: "row" }, scale, addScale)),
        field(t("measurement.measured_at"), when),
        field(`${t("measurement.raw_weight")} (kg)`, weight),
        field(`${t("measurement.impedance")} (Ω)`, impedance, `${t("common.optional")}`),
        field(`${t("measurement.heart_rate")} (bpm)`, heart, `${t("common.optional")}`),
        field(t("common.note"), note, `${t("common.optional")}`),
        field(t("tags.column"), picker.el)),
    ],
    actions: [
      { label: t("common.cancel") },
      { label: t("common.add"), kind: "primary", onClick: async () => {
        const kgValue = numOrNull(weight);
        if (kgValue === null) { weight.focus(); return false; }
        try {
          const r = await api.AddMeasurement({
            person_id: person.value ? Number(person.value) : null,
            scale_id: scale.value ? Number(scale.value) : null,
            measured_at: when.value, weight_kg: kgValue,
            impedance_ohm: intOrNull(impedance), heart_rate_bpm: intOrNull(heart), note: note.value, tags: picker.get(),
          });
          toast(r.status === "unassigned" ? t(`matcher.reason.${r.reason}`) : t("matcher.reason.matched"));
          onDone?.(r);
        } catch (e) { showError(e); return false; }
      } },
    ],
  });
}
