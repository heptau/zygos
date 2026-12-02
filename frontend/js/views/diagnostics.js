import { t, formatDateTime } from "../../i18n.js";
import { api } from "../api.js";
import { h, clear, tag, showError } from "../ui.js";

let showAll = false;

export const view = {
  id: "diagnostics",
  autoRefresh: false,
  timer: null,
  async render(el) {
    clear(el);
    const table = h("div");
    const filter = h("input", { type: "checkbox", checked: showAll, onchange: (ev) => { showAll = ev.target.checked; update(); } });
    el.append(h("div", { class: "page-head" }, h("h1", {}, t("diag.title")), h("span", { class: "spacer" }),
      h("label", { class: "row small" }, filter, t("diag.show_all"))));
    el.append(h("p", { class: "hint" }, t("diag.hint")), h("div", { class: "card" }, h("h2", {}, t("diag.packets")), table));

    const update = async () => {
      try {
        const st = await api.ScannerStatus();
        const devices = showAll ? st.devices : st.devices.filter((d) => d.recognised || d.mfr || d.svc);
        clear(table).append(h("div", { class: "table-wrap" }, h("table", {},
          h("thead", {}, h("tr", {}, ["Address", t("common.name"), "RSSI", "#", "Δ", "Manufacturer data", "Service data", t("measurement.scale"), ""].map((x) => h("th", {}, x)))),
          h("tbody", {}, devices.map((d) => h("tr", {}, h("td", { class: "mono" }, d.address), h("td", {}, d.name), h("td", { class: "num" }, d.rssi), h("td", { class: "num" }, d.count),
            h("td", { class: "num" }, d.changed), h("td", { class: "mono", style: "white-space:normal;word-break:break-all" }, d.mfr), h("td", { class: "mono", style: "white-space:normal;word-break:break-all" }, d.svc),
            h("td", {}, d.recognised ? tag(d.recognised, "ok") : ""),
            h("td", { class: "muted small" }, formatDateTime(d.last))))))));
      } catch (e) { showError(e); }
    };
    await update();
    this.timer = setInterval(update, 1500);
  },
  cleanup() { clearInterval(this.timer); this.timer = null; },
};
