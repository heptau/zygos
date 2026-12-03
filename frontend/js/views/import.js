import { t } from "../../i18n.js";
import { api } from "../api.js";
import { h, clear, tag, field, modal, showError, toast, busy } from "../ui.js";

export const view = {
  id: "import",
  autoRefresh: false,
  async render(el) {
    const people = await api.People();
    clear(el);
    const text = h("textarea", { placeholder: t("import.paste"), spellcheck: false });
    text.addEventListener("input", () => { origin = ""; }); // pasted or edited text: detect the format again
    const person = h("select", {}, h("option", { value: "" }, t("common.none")), people.map((p) => h("option", { value: p.slug }, p.name)));
    const result = h("div");
    const source = h("p", { class: "hint" });
    let origin = ""; // where a loaded file came from (the OKOK spreadsheet is converted to CSV text); empty = detect from the text

    const run = (dry) => async (ev) => {
      if (!text.value.trim()) { text.focus(); return; }
      await busy(ev.currentTarget, async () => {
        try {
          const res = await (dry ? api.PreviewImport : api.RunImport)(text.value, "auto", person.value, origin);
          clear(result).append(report(res, dry));
          if (!dry) toast(t("import.done"));
        } catch (e) { showError(e); }
      });
    };

    el.append(h("div", { class: "page-head" }, h("h1", {}, t("import.title")), h("span", { class: "spacer" }),
      h("button", { class: "btn", type: "button", onclick: formatHelp }, t("import.format_help"))));
    el.append(h("div", { class: "card" },
      text,
      source,
      h("div", { class: "row", style: "margin-top:10px" },
        window.__zygosWeb ? null : h("button", { class: "btn", type: "button", onclick: async () => {
          try {
            const f = await api.ReadImportFile();
            if (!f.name) return;
            text.value = f.text;
            origin = f.origin ?? "";
            clear(source);
            if (f.source === "okok") {
              const match = people.find((p) => p.name.trim().toLowerCase() === (f.person_name ?? "").trim().toLowerCase());
              if (match) person.value = match.slug;
              source.append(t("import.okok_note", { name: f.person_name || "?", rows: f.rows, from: f.from, to: f.to }),
                f.height_cm ? " " + t("import.okok_height", { height: f.height_cm }) : "", match ? "" : " " + t("import.okok_pick"));
            }
          } catch (e) { showError(e); }
        } }, t("import.open_file")),
        h("span", { class: "spacer" }),
        h("label", { class: "field inline" }, t("import.person_for_csv"), person),
        h("span", { class: "spacer" }),
        h("button", { class: "btn", type: "button", onclick: run(true) }, t("import.preview")),
        h("button", { class: "btn primary", type: "button", onclick: run(false) }, t("import.run")))),
      result);
    el.append(await mcpCard());
  },
};

// How to connect an AI agent: the MCP server of this very program.
async function mcpCard() {
  let cfg;
  try { cfg = await api.McpConfig(); } catch { return h("div"); }
  return h("div", { class: "card", style: "margin-top:14px" },
    h("h2", {}, t("import.mcp_title")),
    h("p", { class: "hint" }, t("import.mcp_hint")),
    h("pre", { class: "mono", style: "white-space:pre-wrap;word-break:break-all;background:var(--surface-2);padding:10px;border-radius:8px;margin:0 0 10px" }, cfg.json),
    h("button", { class: "btn", type: "button", onclick: async () => {
      try { await navigator.clipboard.writeText(cfg.json); toast(t("common.copied")); } catch (e) { showError(e); }
    } }, t("import.mcp_copy")));
}

function report(res, dry) {
  const kind = { created: "ok", existing: "", duplicate: "warn", error: "bad" };
  const items = res.items ?? [];
  return h("div", { class: "card", style: "margin-top:14px" },
    dry ? h("p", { class: "hint" }, t("import.preview_note")) : null,
    res.origin ? h("p", { class: "hint" }, t("import.from", { source: t(`import.origin.${res.origin}`) })) : null,
    h("h2", {}, t("import.summary", { created: res.persons_created + res.heights_created + res.measurements_created,
      duplicates: res.heights_duplicate + res.measurements_duplicate, errors: res.errors })),
    items.length === 0 ? null : h("div", { class: "table-wrap" }, h("table", {}, h("tbody", {}, items.map((i) =>
      h("tr", {}, h("td", {}, `${i.kind} #${i.index + 1}`), h("td", {}, tag(t(`import.status.${i.status}`), kind[i.status])), h("td", { style: "white-space:normal" }, i.message ?? "")))))));
}

async function formatHelp() {
  let schema = "";
  try { schema = await api.ImportSchema(); } catch (e) { return showError(e); }
  const pretty = JSON.stringify(JSON.parse(schema), null, 2);
  modal({
    title: t("import.format_help"),
    body: h("pre", { class: "mono" }, pretty),
    actions: [
      { label: t("common.copy"), onClick: async () => { await navigator.clipboard?.writeText(pretty); toast(t("common.copied")); return false; } },
      { label: t("common.close"), kind: "primary" },
    ],
  });
}
