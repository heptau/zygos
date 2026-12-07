import { t, tn, formatDateTime } from "../../i18n.js";
import { api } from "../api.js";
import { h, clear, num, showError, toast, confirmDialog, busy, quietFor, removeAnimated } from "../ui.js";
import { readOnly } from "../state.js";
import { refreshBadge } from "../app-badge.js";
import { contextChips, editContext } from "../tags.js";

export const view = {
  id: "unassigned",
  autoRefresh: true,
  async render(el) {
    const [queue, people] = await Promise.all([api.Unassigned(), api.People()]);
    clear(el);
    const rerender = () => view.render(el).catch(showError);
    const rematch = h("button", { class: "btn", type: "button", disabled: queue.length === 0 || people.length === 0, onclick: (ev) => busy(ev.currentTarget, async () => {
      try {
        const n = await api.RematchUnassigned();
        toast(tn("unassigned.rematched", n));
        rerender();
      } catch (e) { showError(e); }
    }) }, t("measurement.rematch"));
    el.append(h("div", { class: "page-head" }, h("h1", {}, t("unassigned.title")), h("span", { class: "muted" }, tn("unassigned.count", queue.length)), h("span", { class: "spacer" }), readOnly() ? null : rematch));
    refreshBadge();

    if (queue.length === 0) {
      el.append(h("div", { class: "card empty" }, t("unassigned.empty")));
      return;
    }
    if (people.length === 0 && !readOnly()) el.append(h("div", { class: "card empty" }, t("person.none"), h("div", {}, h("a", { href: "#people" }, t("person.add")))));
    if (!readOnly()) el.append(h("p", { class: "hint" }, t("unassigned.ignore_hint")));

    const list = h("div", { class: "queue-list" });
    for (const q of queue) {
      const m = q.measurement;
      const best = q.candidates[0];
      const hint = best ? h("div", { class: "queue-hint" }, t("matcher.hint", { name: best.name, diff: num(best.diff_kg) }), h("div", { class: "hint" }, t(`matcher.reason.${q.reason}`))) : h("div", { class: "hint queue-hint" }, t(`matcher.reason.${q.reason}`));
      const assign = async (id, personId, status) => {
        try { await api.SetAssignment(id, personId, status); rerender(); } catch (e) { showError(e); }
      };
      const buttons = h("div", { class: "row queue-actions" },
        people.map((p) => h("button", { class: `btn ${best && best.person_id === p.id ? "primary" : ""}`, type: "button", onclick: () => assign(m.id, p.id, "manual") }, p.name)),
        h("button", { class: "btn", type: "button", onclick: () => assign(m.id, null, "ignored") }, t("measurement.ignore")),
        h("button", { class: "btn", type: "button", title: t("tags.edit"), onclick: () => editContext(m, rerender) }, "✎"),
        h("button", { class: "btn danger", type: "button", onclick: async () => {
          if (await confirmDialog(t("measurement.delete_confirm"), { danger: true })) {
            try {
              quietFor();
              await api.DeleteMeasurement(m.id);
              await removeAnimated(card);
              refreshBadge();
              if (list.children.length === 0) rerender();
            } catch (e) { showError(e); }
          }
        } }, t("common.delete")));
      const card = h("div", { class: "card queue-row" },
        h("div", {}, h("div", { class: "weight" }, num(m.weight_kg, 1), h("span", { class: "muted small" }, " kg")),
          h("div", { class: "muted small" }, formatDateTime(m.at)),
          h("div", { class: "muted small" }, m.scale_name, m.raw_kg !== m.weight_kg ? ` · ${t("measurement.raw_weight")} ${num(m.raw_kg, 2)}` : ""),
          contextChips(m)),
        hint, readOnly() ? null : buttons);
      list.append(card);
    }
    el.append(list);
  },
};
