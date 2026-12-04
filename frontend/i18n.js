// Translation helpers of the frontend. They mirror internal/i18n (Go): a flat
// catalog of dot-namespaced keys, "{name}" placeholders and the plural forms
// ".one" / ".few" / ".other". The Go side sends the complete catalog of the
// language (English filling any gaps), see setCatalog.
//
// No side effects at import time; call setCatalog() once at startup, then
// applyDOM() to translate the static HTML marked with data-i18n attributes.

let language = "en";
let catalog = {};

/** Installs the catalog sent by the Go side. */
export function setCatalog(lang, dict) {
  language = lang;
  catalog = dict || {};
}

export function getLanguage() {
  return language;
}

function interpolate(template, vars) {
  if (!vars) return template;
  return template.replace(/\{([A-Za-z_][A-Za-z0-9_]*)\}/g, (whole, name) =>
    Object.prototype.hasOwnProperty.call(vars, name) ? String(vars[name]) : whole);
}

/** Translates key; an unknown key is returned as it is (and warned about). */
export function t(key, vars) {
  const template = Object.prototype.hasOwnProperty.call(catalog, key) ? catalog[key] : undefined;
  if (template === undefined) {
    console.warn(`i18n: missing key "${key}"`);
    return interpolate(key, vars);
  }
  return interpolate(template, vars);
}

/**
 * The plural form of a whole number: Czech one (1), few (2-4), other; Polish one (1), few (2-4 but not 12-14,
 * 22-24, ...), other; French one (0, 1), other; others one (1), other. Mirrors pluralForm in internal/i18n.
 */
export function pluralForm(lang, n) {
  if (lang === "pl") {
    if (n === 1) return "one";
    if (n % 10 >= 2 && n % 10 <= 4 && (n % 100 < 12 || n % 100 > 14)) return "few";
    return "other";
  }
  if (lang === "fr") return n === 0 || n === 1 ? "one" : "other";
  if (lang === "cs") {
    if (n === 1) return "one";
    if (n >= 2 && n <= 4) return "few";
    return "other";
  }
  return n === 1 ? "one" : "other";
}

/** Translates a plural key for the count n; {n} is filled in as well. */
export function tn(key, n, vars) {
  const all = { ...vars, n };
  const exact = `${key}.${pluralForm(language, n)}`;
  const k = Object.prototype.hasOwnProperty.call(catalog, exact) ? exact : `${key}.other`;
  return t(k, all);
}

const ATTRIBUTES = {
  "data-i18n": null, // the text content
  "data-i18n-title": "title",
  "data-i18n-placeholder": "placeholder",
  "data-i18n-aria-label": "aria-label",
  "data-i18n-alt": "alt",
  "data-i18n-label": "label",
};

/** Translates every element below root marked with a data-i18n* attribute. */
export function applyDOM(root = document) {
  for (const [attr, target] of Object.entries(ATTRIBUTES)) {
    for (const el of root.querySelectorAll(`[${attr}]`)) {
      const text = t(el.getAttribute(attr));
      if (target === null) el.textContent = text;
      else el.setAttribute(target, text);
    }
  }
}

/** A number in the language's format with a fixed count of decimals (1,5 or 1.5). */
export function formatNumber(value, decimals = 1) {
  if (value === null || value === undefined || Number.isNaN(value)) return "-";
  return new Intl.NumberFormat(language, { minimumFractionDigits: decimals, maximumFractionDigits: decimals }).format(value);
}

/** A date (Date or ISO string) in the language's format. */
export function formatDate(value, options = { dateStyle: "medium" }) {
  return new Intl.DateTimeFormat(language, options).format(new Date(value));
}

/** A date and time (Date or ISO string) in the language's format and the local time zone. */
export function formatDateTime(value) {
  return new Intl.DateTimeFormat(language, { dateStyle: "medium", timeStyle: "short" }).format(new Date(value));
}
