import { setCatalog, applyDOM, t, formatNumber } from "../i18n.js";
import { api, setKnownKeys } from "./api.js";
import { h, clear, showError, toast, quiet } from "./ui.js";
import { state, loadPrefs, readOnly } from "./state.js";
import { refreshBadge } from "./app-badge.js";
import { openMeasurementDialog } from "./measurement-dialog.js";
import { initLive } from "./live-dialog.js";

import { view as overview } from "./views/overview.js";
import { view as unassigned } from "./views/unassigned.js";
import { view as people } from "./views/people.js";
import { view as importView } from "./views/import.js";
import { view as scales } from "./views/scales.js";
import { view as diagnostics } from "./views/diagnostics.js";
import { view as settings } from "./views/settings.js";

const views = Object.fromEntries([overview, unassigned, people, importView, scales, diagnostics, settings].map((v) => [v.id, v]));
const main = document.getElementById("main");
let current = null;
let currentArg = "";
let scanner = { state: "starting", detail: "", last_adv: 0 };

/** "auto" follows the system; "light" and "dark" force it (CSS keys off data-theme on <html>). */
function applyTheme(theme) {
  const root = document.documentElement;
  if (theme === "light" || theme === "dark") root.dataset.theme = theme;
  else delete root.dataset.theme;
}

function applyBootstrap(b) {
  state.bootstrap = b;
  applyTheme(b.theme);
  setCatalog(b.language, b.catalog);
  setKnownKeys(b.catalog);
  document.documentElement.lang = b.language;
  applyDOM(document);
  renderStatus();
}

// Hash routes: "#people", "#unassigned", ..., "#person/<id>" (the overview of one person).
async function show(hash) {
  const [name, arg = ""] = hash.split("/");
  let id = name === "person" || name === "" ? "overview" : name;
  if (readOnly() && (id === "import" || id === "scales")) id = "overview"; // nothing to look at there, only things to change
  const view = views[id] ?? overview;
  current?.cleanup?.();
  current = view;
  currentArg = arg;
  await renderNavPeople(view.id === "overview" ? (await personFor(arg)) : null);
  clear(main);
  try {
    await view.render(main, arg);
  } catch (e) {
    showError(e);
  }
  main.scrollTop = 0;
}

const route = () => show(location.hash.slice(1));

// The person an overview route shows: the one in the URL, else the last one looked at, else the first.
async function personFor(arg) {
  const people = await api.People();
  const want = Number(arg) || state.personId;
  return (people.find((p) => p.id === want) ?? people[0])?.id ?? null;
}

const initials = (name) => {
  const words = String(name).trim().split(/\s+/).filter(Boolean);
  const letters = words.length > 1 ? [words[0], words[words.length - 1]] : [words[0] ?? "?"];
  return letters.map((w) => [...w][0].toUpperCase()).join("");
};

// The people in the menu, each linking to their own overview.
async function renderNavPeople(activeId) {
  const box = document.getElementById("nav-people");
  let people = [];
  try { people = await api.People(); } catch { return; }
  if (activeId === undefined) activeId = current?.id === "overview" ? await personFor(currentArg) : null;
  // In the narrow menu only the initials fit; the full name stays as the tooltip.
  box.replaceChildren(...people.map((p) => h("a", {
    href: `#person/${p.id}`, class: p.id === activeId ? "active" : "", title: p.name,
  }, h("span", { class: "nav-full" }, p.name), h("span", { class: "nav-ini", "aria-hidden": "true" }, initials(p.name)))));
  for (const a of document.querySelectorAll("#nav > a")) a.classList.toggle("active", a.dataset.view === current?.id && current.id !== "overview");
}

// Refresh the current view when data changed, unless the user is typing in it.
let refreshTimer = null;
function onDataChanged() {
  refreshBadge();
  renderNavPeople();
  if (!current?.autoRefresh || Date.now() < quiet.until) return;
  clearTimeout(refreshTimer);
  refreshTimer = setTimeout(async function attempt() {
    const typing = main.contains(document.activeElement) && document.activeElement.matches("input, textarea, select");
    // The weighing dialog only shows a number; the page behind it may be redrawn. Any other dialog or typing
    // postpones the redraw (it is retried, not dropped), so a new measurement always shows up without a reload.
    if (typing || document.querySelector("dialog[open]:not(.live)")) { refreshTimer = setTimeout(attempt, 800); return; }
    const top = main.scrollTop;
    try { await current.render(main, currentArg); main.scrollTop = top; } catch (e) { showError(e); }
  }, 150);
}

// --- status bar --------------------------------------------------------------

function renderStatus() {
  const dot = document.getElementById("scanner-dot");
  const text = document.getElementById("scanner-text");
  const action = document.getElementById("scanner-action");
  if (!state.bootstrap) return;
  const s = scanner.state;
  dot.className = `dot ${s === "listening" ? "ok" : s === "starting" ? "wait" : "bad"}`;
  let label = t(`status.scanner.${s}`);
  if (s === "listening") {
    label += scanner.last_adv
      ? ` · ${t("status.last_packet", { seconds: Math.max(0, Math.round((Date.now() - scanner.last_adv) / 1000)) })}`
      : ` · ${t("status.no_packet")}`;
  } else if (scanner.detail) {
    label += ` (${scanner.detail})`;
  }
  text.textContent = label;
  action.hidden = s !== "unauthorized";
}

document.getElementById("scanner-action").addEventListener("click", (ev) => {
  ev.preventDefault();
  window.runtime?.BrowserOpenURL?.("x-apple.systempreferences:com.apple.preference.security?Privacy_Bluetooth");
});
if (readOnly()) { // a read-only web server: no adding, importing or scale setup
  document.getElementById("test-measurement").hidden = true;
  for (const a of document.querySelectorAll('#nav a[data-view="import"], #nav a[data-view="scales"]')) a.hidden = true;
}
document.getElementById("test-measurement").addEventListener("click", () => openMeasurementDialog({ personId: null, onDone: onDataChanged }));

window.addEventListener("zygos:language", async (ev) => {
  applyBootstrap(ev.detail);
  await route();
});
// The look settings changed (theme, show empty items): apply them and redraw.
window.addEventListener("zygos:ui", async (ev) => {
  Object.assign(state.bootstrap, ev.detail);
  applyTheme(state.bootstrap.theme);
  if (current) await route();
});
window.addEventListener("hashchange", route);
window.matchMedia?.("(prefers-color-scheme: dark)").addEventListener?.("change", () => current && onDataChanged());

// --- start ---------------------------------------------------------------------

async function start() {
  loadPrefs();
  try {
    applyBootstrap(await api.Bootstrap([...navigator.languages]));
  } catch (e) {
    main.append(h("div", { class: "card empty" }, String(e.message)));
    return;
  }
  window.runtime?.EventsOn("scanner:status", (s) => { scanner = s; renderStatus(); });
  window.runtime?.EventsOn("data:changed", onDataChanged);
  // Events of the scale pipeline.
  window.runtime?.EventsOn("scale:found", (e) => { toast(t("scale.found", { name: e.name })); onDataChanged(); });
  window.runtime?.EventsOn("scale:pending_weighing", (e) => toast(t("scale.pending_weighing", { weight: formatNumber(e.weight_kg, 1), name: e.name }), "error"));
  initLive();
  window.runtime?.EventsOn("export:synced", (r) => { if (r?.errors?.length) toast(r.errors[0], "error"); });
  setInterval(renderStatus, 1000);
  api.ScannerStatus().then((s) => { scanner = s; renderStatus(); }).catch(() => {});
  refreshBadge();
  await route();
}

start();
