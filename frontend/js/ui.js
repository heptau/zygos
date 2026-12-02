// Small DOM helpers. Text is always set as text (never as HTML), so data from
// the database or an import cannot inject markup.
import { t, formatNumber } from "../i18n.js";
import { errorText } from "./api.js";

/** Builds an element: h("div", {class: "x", onclick: fn}, "text", child, [more]). */
export function h(tag, attrs, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === null || v === undefined || v === false) continue;
    if (k === "class") el.className = v;
    else if (k === "dataset") Object.assign(el.dataset, v);
    else if (k.startsWith("on") && typeof v === "function") el.addEventListener(k.slice(2), v);
    else if (k in el && !["list", "form", "type"].includes(k) && typeof v !== "object") el[k] = v;
    else el.setAttribute(k, v === true ? "" : v);
  }
  append(el, children);
  return el;
}

function append(el, children) {
  for (const c of children.flat(Infinity)) {
    if (c === null || c === undefined || c === false) continue;
    el.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
}

export function clear(el) {
  el.replaceChildren();
  return el;
}

// --- numbers -------------------------------------------------------------

export const num = (v, dp = 1) => formatNumber(v, dp);
export const kg = (v, dp = 1) => (v === null || v === undefined ? "–" : `${formatNumber(v, dp)} kg`);

// --- removing items without redrawing the page -----------------------------

// While set, the view is not redrawn when the data change (the change was made by the user right here
// and the page already shows the result, so deleting the next item stays where it was).
export const quiet = { until: 0 };
export const quietFor = (ms = 2000) => { quiet.until = Date.now() + ms; };

/** Lets an element fade and collapse, then removes it; resolves when it is gone. */
export function removeAnimated(el) {
  return new Promise((resolve) => {
    const done = () => { el.remove(); resolve(); };
    if (window.matchMedia?.("(prefers-reduced-motion: reduce)").matches) return done();
    if (el.tagName === "TR") {
      el.classList.add("removing");
    } else {
      el.style.height = `${el.offsetHeight}px`;
      el.style.overflow = "hidden";
      el.style.transition = "height .25s ease, opacity .2s ease, margin .25s ease, padding .25s ease";
      requestAnimationFrame(() => requestAnimationFrame(() => {
        Object.assign(el.style, { height: "0", opacity: "0", marginTop: "0", marginBottom: "0", paddingTop: "0", paddingBottom: "0", borderWidth: "0" });
      }));
    }
    setTimeout(done, 300);
  });
}

// --- toasts and dialogs ----------------------------------------------------

export function toast(message, kind = "info") {
  const el = h("div", { class: `toast ${kind}`, role: kind === "error" ? "alert" : "status" }, message);
  document.getElementById("toasts").append(el);
  setTimeout(() => el.remove(), kind === "error" ? 7000 : 3500);
}

/** Shows an error from the backend as a toast. */
export function showError(e) {
  console.error(e);
  toast(errorText(e), "error");
}

/**
 * A modal dialog. actions: [{label, kind: "primary"|"danger"|"", onClick}] where
 * onClick may return false to keep the dialog open. Returns {close, el}.
 */
export function modal({ title, body, actions = [], onClose }) {
  const dlg = h("dialog", {},
    h("div", { class: "dlg-head" }, title),
    h("div", { class: "dlg-body" }, body),
    h("div", { class: "dlg-foot" }, actions.map((a) => h("button", {
      class: `btn ${a.kind || ""}`, type: "button",
      onclick: async () => { if ((await a.onClick?.()) !== false) close(); },
    }, a.label))));
  const close = () => { dlg.close(); dlg.remove(); onClose?.(); };
  dlg.addEventListener("cancel", (e) => { e.preventDefault(); close(); });
  document.body.append(dlg);
  dlg.showModal();
  dlg.querySelector("input, select, textarea")?.focus();
  return { close, el: dlg };
}

export function confirmDialog(message, { danger = false } = {}) {
  return new Promise((resolve) => {
    let answered = false;
    const answer = (v) => { answered = true; resolve(v); };
    modal({
      title: message, body: [],
      actions: [
        { label: t("common.cancel"), onClick: () => answer(false) },
        { label: t("common.confirm"), kind: danger ? "danger" : "primary", onClick: () => answer(true) },
      ],
      onClose: () => { if (!answered) resolve(false); },
    });
  });
}

// --- form pieces -----------------------------------------------------------

export function field(label, input, hint) {
  return h("label", { class: "field" }, label, input, hint ? h("span", { class: "hint" }, hint) : null);
}

/** Today as YYYY-MM-DD in local time. */
export function today() {
  const d = new Date();
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}

/** Now as the value of a datetime-local input. */
export function nowLocal() {
  const d = new Date();
  return `${today()}T${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
}

/** Number input value -> number or null. */
export function numOrNull(input) {
  const v = input.value.trim().replace(",", ".");
  if (v === "") return null;
  const n = Number(v);
  return Number.isFinite(n) ? n : null;
}

export function intOrNull(input) {
  const n = numOrNull(input);
  return n === null ? null : Math.round(n);
}

/** A coloured tag. */
export const tag = (text, kind = "") => h("span", { class: `tag ${kind}` }, text);

/** Makes a button show it is busy while fn runs. */
export async function busy(button, fn) {
  button.disabled = true;
  try { return await fn(); } finally { button.disabled = false; }
}
