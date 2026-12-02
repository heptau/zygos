// State shared by the views: the bootstrap data from the backend and the selected person.
export const state = {
  bootstrap: null, // language, catalog, version, ...
  personId: null,
  range: "90d",
  smoothing: "line", // weight and BMI charts: "line" joins the measurements, "average" draws the moving average instead
};

function storage() {
  try { return window.localStorage; } catch { return null; }
}

export function loadPrefs() {
  const s = storage();
  if (!s) return;
  state.personId = Number(s.getItem("zygos.person")) || null;
  state.range = s.getItem("zygos.range") || "90d";
  state.smoothing = s.getItem("zygos.smoothing") === "average" ? "average" : "line";
}

export function selectPerson(id) {
  state.personId = id;
  try { storage()?.setItem("zygos.person", String(id)); } catch { /* private mode */ }
}

export function selectRange(range) {
  state.range = range;
  try { storage()?.setItem("zygos.range", range); } catch { /* private mode */ }
}

/** Reads a CSS custom property (for SVG colours). */
export function cssVar(name) {
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim() || "#888";
}

export function selectSmoothing(mode) {
  state.smoothing = mode;
  try { storage()?.setItem("zygos.smoothing", mode); } catch { /* private mode */ }
}
