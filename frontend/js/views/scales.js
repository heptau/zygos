import { t, formatDateTime } from "../../i18n.js";
import { api } from "../api.js";
import { h, clear, num, tag, field, numOrNull, showError, toast, confirmDialog, busy } from "../ui.js";

const STATUS_KIND = { approved: "ok", pending: "warn", ignored: "" };

export const view = {
  id: "scales",
  autoRefresh: true,
  async render(el) {
    const scales = await api.Scales();
    clear(el);
    const rerender = () => view.render(el).catch(showError);
    el.append(h("div", { class: "page-head" }, h("h1", {}, t("scale.title")), h("span", { class: "spacer" }),
      h("button", { class: "btn", type: "button", onclick: async () => {
        const name = window.prompt(t("scale.name"));
        if (!name) return;
        try { await api.AddManualScale(name); rerender(); } catch (e) { showError(e); }
      } }, `${t("common.add")} ${t("measurement.scale").toLowerCase()}`)));
    el.append(h("p", { class: "hint" }, t("scale.calibration_hint")));
    if (scales.length === 0) {
      el.append(h("div", { class: "card empty" }, t("scale.none")));
      return;
    }
    el.append(h("div", { class: "stack" }, scales.map((s) => card(s, rerender))));
  },
};

function card(s, rerender) {
  const name = h("input", { type: "text", value: s.name, "aria-label": t("common.name") });
  const offset = h("input", { type: "number", step: "0.05", value: s.offset_kg });
  const factor = h("input", { type: "number", step: "0.001", value: s.scale_factor });
  const truth = h("input", { type: "number", step: "0.05", min: "0.1", placeholder: "kg" });
  const act = (fn) => async (ev) => { try { await busy(ev.currentTarget, fn); } catch (e) { showError(e); } };

  const statusButtons = ["approved", "ignored"].filter((st) => st !== s.status).map((st) =>
    h("button", { class: "btn small", type: "button", onclick: act(async () => { await api.SetScaleStatus(s.id, st); rerender(); }) },
      st === "approved" ? t("scale.approve") : st === "ignored" ? t("scale.ignore") : t(`scale.status.${st}`)));

  return h("div", { class: "card" },
    h("div", { class: "row" },
      name,
      h("button", { class: "btn small", type: "button", onclick: act(async () => { await api.RenameScale(s.id, name.value); toast(t("common.save") + " ✓"); rerender(); }) }, t("scale.rename")),
      tag(t(`scale.status.${s.status}`), STATUS_KIND[s.status]), h("span", { class: "spacer" }), statusButtons,
      h("button", { class: "btn small danger", type: "button", onclick: async () => {
        if (!(await confirmDialog(t("common.delete") + " " + s.name + "?", { danger: true }))) return;
        try { await api.DeleteScale(s.id); rerender(); } catch (e) { showError(e); }
      } }, t("common.delete"))),
    h("div", { class: "meta-grid" },
      meta(t("scale.identifier"), h("span", { class: "mono" }, s.address)),
      meta(t("scale.driver"), s.driver),
      meta(t("scale.last_seen"), s.last_reading_at ? formatDateTime(s.last_reading_at) : t("common.never")),
      meta(t("scale.measurement_count"), String(s.measurements))),
    s.connects ? h("p", { class: "hint" }, t("scale.connects_hint")) : null,
    s.config.length ? configBlock(s, act, rerender) : null,
    h("div", { class: "grid cols-2" },
      h("div", {}, h("h3", {}, t("nav.scales")),
        h("div", { class: "row" }, field(t("scale.offset"), offset), field(t("scale.factor"), factor),
          h("button", { class: "btn primary", type: "button", style: "align-self:flex-end", onclick: act(async () => {
            await api.SetCalibration(s.id, numOrNull(offset) ?? 0, numOrNull(factor) ?? 1);
            toast(t("common.save") + " ✓");
            rerender();
          }) }, t("common.save")))),
      h("div", {}, h("h3", {}, t("scale.calibrate_from_reference")),
        h("div", { class: "row" }, field(t("scale.reference_weight"), truth),
          h("button", { class: "btn", type: "button", style: "align-self:flex-end", disabled: s.measurements === 0, onclick: act(async () => {
            const v = numOrNull(truth);
            if (v === null) { truth.focus(); return; }
            await api.CalibrateFromReference(s.id, v);
            toast(t("common.save") + " ✓");
            rerender();
          }) }, t("common.apply"))),
        h("p", { class: "hint" }, t("scale.reference_hint")))));
}

function meta(label, value) {
  return h("div", {}, h("div", { class: "meta-label" }, label), h("div", { class: "meta-value" }, value));
}

// configBlock: values the user enters for the scale (bindkey and MAC of a Xiaomi S200/S400).
function configBlock(s, act, rerender) {
  const inputs = s.config.map((c) => {
    const input = h("input", { type: c.secret ? "password" : "text", class: "mono", autocomplete: "off", spellcheck: "false",
      value: c.secret ? "" : c.value, placeholder: c.secret && c.set ? t("scale.config.keep") : "" });
    return { c, input };
  });
  return h("div", { style: "margin-bottom:12px" },
    h("h3", {}, t("scale.config.title")),
    h("p", { class: "hint" }, t("scale.config.hint")),
    h("div", { class: "row" }, inputs.map(({ c, input }) => field(t(`scale.config.${c.key}`), input)),
      h("button", { class: "btn primary", type: "button", style: "align-self:flex-end", onclick: act(async () => {
        const values = {};
        for (const { c, input } of inputs) {
          if (c.secret && input.value.trim() === "") continue; // keep the stored secret
          values[c.key] = input.value.trim();
        }
        await api.SetScaleConfig(s.id, values);
        toast(t("common.save") + " ✓");
        rerender();
      }) }, t("common.save"))));
}
