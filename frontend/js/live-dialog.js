// The big weighing dialog: while a scale reports weights, its number is shown large and
// follows the scale; when the measurement is stored, the person it was assigned to appears.
// It disappears a while after the scale falls silent.
import { t } from "../i18n.js";
import { h, num } from "./ui.js";

const SETTLING_MS = 8000; // a scale that paused may continue
const FINAL_MS = 6000;    // the result stays readable for a while

const entries = new Map(); // scale id -> {name, kg, final, person, stored, timer, el}
let dlg = null;

function ensureDialog() {
  if (dlg) return dlg;
  const body = h("div", { class: "dlg-body" });
  dlg = h("dialog", { class: "live", "aria-live": "polite" },
    h("div", { class: "dlg-head" }, t("live.title")), body,
    h("div", { class: "dlg-foot" }, h("button", { class: "btn", type: "button", onclick: closeAll }, t("common.close"))));
  dlg.addEventListener("cancel", (e) => { e.preventDefault(); closeAll(); });
  dlg.body = body;
  document.body.append(dlg);
  return dlg;
}

function closeAll() {
  for (const e of entries.values()) clearTimeout(e.timer);
  entries.clear();
  dlg?.close();
  dlg?.remove();
  dlg = null;
}

function update(id, patch) {
  const e = { ...(entries.get(id) ?? { name: "", kg: 0, final: false, person: "", stored: false }), ...patch };
  clearTimeout(e.timer);
  e.timer = setTimeout(() => remove(id), e.final ? FINAL_MS : SETTLING_MS);
  entries.set(id, e);
  render();
}

function remove(id) {
  entries.delete(id);
  if (entries.size === 0) closeAll();
  else render();
}

function render() {
  const d = ensureDialog();
  d.body.replaceChildren(...[...entries.entries()].map(([id, e]) => {
    const who = !e.final ? t("live.measuring") : !e.stored ? t("live.saving") : e.person || t("live.unassigned");
    return h("div", { class: `live-card ${e.final ? "final" : ""} ${e.final && e.stored && !e.person ? "unassigned" : ""}`, dataset: { scale: id } },
      h("div", { class: "live-scale" }, e.driver ? `${e.name} · ${t("live.driver", { driver: e.driver })}` : e.name),
      h("div", { class: "live-weight" }, num(e.kg, 1), h("small", {}, "kg")),
      h("div", { class: "live-who" }, who));
  }));
  if (!d.open) d.showModal();
}

export function initLive() {
  const on = window.runtime?.EventsOn;
  if (!on) return;
  window.runtime.EventsOn("scale:live", (e) => update(e.scale_id, { name: e.scale_name, driver: e.driver, kg: e.weight_kg, final: e.final, stored: false, person: "" }));
  window.runtime.EventsOn("measurement:new", (e) => update(e.scale_id, { name: e.scale_name, driver: e.driver, kg: e.weight_kg, final: true, stored: true, person: e.person_name || "" }));
}
