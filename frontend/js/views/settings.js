import { t } from "../../i18n.js";
import { api, setKnownKeys } from "../api.js";
import { h, clear, field, numOrNull, showError, toast, busy } from "../ui.js";
import { state, readOnly } from "../state.js";

export const view = {
  id: "settings",
  autoRefresh: false,
  async render(el) {
    const settings = await api.Settings();
    const web = !!window.__zygosWeb; // opened in a browser: what needs this computer's dialogs or its owner is not offered
    clear(el);
    const rerender = () => view.render(el).catch(showError);
    el.append(h("div", { class: "page-head" }, h("h1", {}, t("settings.title"))));

    // language
    const boot = state.bootstrap;
    const lang = h("select", { onchange: async (ev) => {
      try {
        const b = await api.SetLanguage(ev.target.value, [...navigator.languages]);
        window.dispatchEvent(new CustomEvent("zygos:language", { detail: b }));
      } catch (e) { showError(e); }
    } },
      h("option", { value: "auto", selected: boot.language_pref === "auto" }, t("settings.language.auto")),
      boot.languages.map((l) => h("option", { value: l.code, selected: boot.language_pref === l.code }, l.name)));

    // export
    const exportResult = h("div", { class: "hint" });
    const exportCard = h("div", { class: "card" },
      h("h2", {}, t("settings.export.title")),
      h("p", { class: "hint" }, t("settings.export.hint")),
      h("div", { class: "row" },
        h("span", { class: settings.export_set ? "mono" : "muted" }, settings.export_set ? settings.export_folder : t("settings.export.none")),
        h("span", { class: "spacer" }),
        h("button", { class: "btn", type: "button", onclick: async () => { try { await api.ChooseExportFolder(); rerender(); } catch (e) { showError(e); } } }, t("common.choose")),
        settings.export_set ? h("button", { class: "btn", type: "button", onclick: async () => { try { await api.ClearExportFolder(); rerender(); } catch (e) { showError(e); } } }, t("common.clear")) : null,
        h("button", { class: "btn primary", type: "button", disabled: !settings.export_set, onclick: (ev) => busy(ev.currentTarget, async () => {
          try {
            const r = await api.ExportNow();
            clear(exportResult).append(r.errors.length === 0 ? t("settings.export.done") : r.errors.join("\n"));
            if (r.errors.length === 0) toast(t("settings.export.done"));
          } catch (e) { showError(e); }
        }) }, t("settings.export.now"))),
      exportResult);

    // matching
    const gap = h("input", { type: "number", step: "0.1", min: "0.1", max: "20", value: settings.ambiguity_gap_kg });
    const matching = h("div", { class: "card" }, h("h2", {}, t("settings.matching.title")),
      h("div", { class: "row" }, field(t("settings.matching.gap"), gap),
        h("button", { class: "btn", type: "button", style: "align-self:flex-end", onclick: async () => {
          try { await api.SetMatcherGap(numOrNull(gap) ?? 1.5); toast(t("common.save") + " ✓"); } catch (e) { showError(e); }
        } }, t("common.save"))));

    // system integration (menu bar app: notifications and start at login)
    let system = null;
    if (settings.shell_supported) {
      const check = (checked, onchange) => h("input", { type: "checkbox", checked, onchange: async (ev) => {
        try { await onchange(ev.target.checked); toast(t("common.save") + " ✓"); } catch (e) { ev.target.checked = !ev.target.checked; showError(e); }
      } });
      system = h("div", { class: "card" }, h("h2", {}, t("settings.system.title")),
        h("label", { class: "field" }, t("settings.menu_bar"),
          h("div", { class: "row" }, check(settings.menu_bar, (on) => api.SetMenuBarIcon(on)), h("span", { class: "hint" }, t("settings.menu_bar_hint")))),
        h("label", { class: "field" }, t("settings.notifications"),
          h("div", { class: "row" }, check(settings.notifications, (on) => api.SetNotifications(on)), h("span", { class: "hint" }, t("settings.notifications_hint")))),
        settings.launch_known ? h("label", { class: "field" }, t("settings.launch_at_login"),
          h("div", { class: "row" }, check(settings.launch_at_login, (on) => api.SetLaunchAtLogin(on)), h("span", { class: "hint" }, t("settings.launch_hint")))) : null);
    }

    // automatic backup: only into a folder the user chose
    let autoBackup = null;
    if (settings.backup_supported) {
      autoBackup = h("div", { class: "card" }, h("h2", {}, t("settings.backup.auto")),
        h("p", { class: "hint" }, t("settings.backup.auto_hint")),
        h("div", { class: "row" },
          h("span", { class: settings.backup_set ? "mono" : "muted" }, settings.backup_set ? settings.backup_folder : t("settings.backup.not_set")),
          h("span", { class: "spacer" }),
          h("button", { class: "btn", type: "button", onclick: async () => { try { await api.ChooseBackupFolder(); rerender(); } catch (e) { showError(e); } } }, t("common.choose")),
          settings.backup_set ? h("button", { class: "btn", type: "button", onclick: async () => { try { await api.ClearBackupFolder(); rerender(); } catch (e) { showError(e); } } }, t("common.clear")) : null),
        settings.backup_set ? h("p", { class: "hint" }, settings.backup_last ? t("settings.backup.status", { n: settings.backup_count, last: settings.backup_last }) : t("settings.backup.none")) : null);
    }

    // web server: the window in a browser. Every change applies at once (no Save button);
    // the settings are managed only at this computer.
    let webCard = null;
    if (!web) {
      const ws = await api.WebServer();
      if (ws.supported) {
        const split = (text) => text.split(/[,;]\s*/).join("\n");
        const enabled = h("input", { type: "checkbox", checked: ws.enabled });
        const port = h("input", { type: "number", min: "1024", max: "65535", step: "1", value: ws.port, style: "width:100px" });
        const allow = h("textarea", { rows: "4", spellcheck: "false", class: "mono" }, split(ws.allow));
        const mode = h("select", {},
          h("option", { value: "readonly", selected: ws.read_only }, t("settings.web.mode.readonly")),
          h("option", { value: "full", selected: !ws.read_only }, t("settings.web.mode.full")));
        const status = h("div", { class: "hint" });
        const show = (d) => {
          clear(status);
          if (d.error) status.append(h("span", { style: "color:var(--danger)" }, t("settings.web.error", { message: d.error })));
          else if (d.running) status.append(t("settings.web.running"), " ", d.urls.map((u, i) => [i ? " · " : "", h("a", { href: u, target: "_blank", rel: "noopener", class: "mono" }, u)]));
          else status.append(t("settings.web.stopped"));
        };
        show(ws);
        // One function for every control: it sends all the values, the server restarts only as needed.
        const apply = async () => {
          try { show(await api.SetWebServer(enabled.checked, Number(port.value), allow.value, mode.value === "readonly")); } catch (e) { showError(e); rerender(); }
        };
        for (const control of [enabled, port, allow, mode]) control.addEventListener("change", apply);
        webCard = h("div", { class: "card" }, h("h2", {}, t("settings.web.title")),
          h("p", { class: "hint" }, t("settings.web.hint")),
          h("label", { class: "field" }, t("settings.web.enable"), h("div", { class: "row" }, enabled)),
          h("div", { class: "row" }, field(t("settings.web.mode"), mode, t("settings.web.mode_hint")), field(t("settings.web.port"), port)),
          field(t("settings.web.allow"), allow, t("settings.web.allow_hint")),
          h("div", { class: "row", style: "margin-top:10px" },
            h("button", { class: "btn", type: "button", onclick: () => { allow.value = split(ws.default_allow); apply(); } }, t("settings.web.defaults")),
            h("span", { class: "spacer" })),
          status);
      }
    }

    // look: theme and empty items
    const ui = (patch) => window.dispatchEvent(new CustomEvent("zygos:ui", { detail: patch }));
    const theme = h("select", { onchange: async (ev) => {
      try { const s = await api.SetTheme(ev.target.value); ui({ theme: s.theme }); } catch (e) { showError(e); }
    } }, ["auto", "light", "dark"].map((v) => h("option", { value: v, selected: settings.theme === v }, t(`settings.theme.${v}`))));
    const showEmpty = h("input", { type: "checkbox", checked: settings.show_empty, onchange: async (ev) => {
      try { const s = await api.SetShowEmpty(ev.target.checked); ui({ show_empty: s.show_empty }); } catch (e) { ev.target.checked = !ev.target.checked; showError(e); }
    } });
    const look = h("div", { class: "card" }, h("h2", {}, t("settings.look.title")),
      h("div", { class: "row" }, field(t("settings.theme"), theme)),
      h("label", { class: "field", style: "margin-top:10px" }, t("settings.show_empty"),
        h("div", { class: "row" }, showEmpty, h("span", { class: "hint" }, t("settings.show_empty_hint")))));

    // backup and about
    const backup = h("div", { class: "card" },
      h("div", { class: "row" }, h("button", { class: "btn", type: "button", onclick: async () => {
        try { const p = await api.BackupDatabase(); if (p) toast(`${t("settings.backup_done")} ${p}`); } catch (e) { showError(e); }
      } }, t("settings.backup")), h("span", { class: "spacer" }),
        h("span", { class: "muted small" }, `Zygos ${settings.version}${settings.sandboxed ? " · sandbox" : ""} · `, h("span", { class: "mono" }, settings.data_dir))));

    el.append(h("div", { class: "stack" }, h("div", { class: "card" }, h("div", { class: "row" }, field(t("settings.language"), lang))), look, web ? null : exportCard, readOnly() ? null : matching, web ? null : system, web ? null : autoBackup, webCard, web ? null : backup));
  },
};
