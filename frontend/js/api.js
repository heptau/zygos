// The backend: every method of the Go facade (internal/api) as an async
// function. Failures become Errors with a `code` (see internal/api/errors.go).
import { t, getLanguage } from "../i18n.js";

function backend() {
  const b = window.go && window.go.api && window.go.api.API;
  if (!b) throw new Error("backend not available");
  return b;
}

function parseError(e) {
  const text = typeof e === "string" ? e : (e && e.message) || String(e);
  const m = /^([a-z_]+): ([\s\S]*)$/.exec(text);
  const err = new Error(m ? m[2] : text);
  err.code = m ? m[1] : "";
  return err;
}

/** api.People(), api.Overview(id), ...: see internal/api. */
export const api = new Proxy({}, {
  get: (_, name) => async (...args) => {
    try {
      return await backend()[name](...args);
    } catch (e) {
      throw parseError(e);
    }
  },
});

/** A user-facing, translated text for an error from the backend. */
export function errorText(e) {
  const key = `error.${e.code}`;
  if (e.code && key in window.__catalogKeys) return t(key, { message: e.message });
  return t("error.generic", { message: e.message });
}

/** Called once by app.js with the loaded catalog, so errorText can test for keys. */
export function setKnownKeys(catalog) {
  window.__catalogKeys = catalog;
}

export { getLanguage };
