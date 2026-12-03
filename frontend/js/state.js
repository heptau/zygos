// State shared by the views: the bootstrap data from the backend and the selected person.
export const state = {
  bootstrap: null, // language, catalog, version, ...
  personId: null,
  range: "90d",
  charts: 2, // charts per row on wide windows (1-3)
  view: null, // the dragged/custom time window {personId, from, to}, kept while range is "custom"
  smoothing: "line", // weight and BMI charts: "line" joins the measurements, "7"/"14"/"30"/"90" draws the moving average over that many days instead
};

function storage() {
  try { return window.localStorage; } catch { return null; }
}

export function loadPrefs() {
  const s = storage();
  if (!s) return;
  state.personId = Number(s.getItem("zygos.person")) || null;
  state.range = s.getItem("zygos.range") || "90d";
  state.charts = [1, 2, 3].includes(Number(s.getItem("zygos.charts"))) ? Number(s.getItem("zygos.charts")) : 2;
  const sm = s.getItem("zygos.smoothing");
  state.smoothing = sm === "average" ? "14" : ["7", "14", "30", "90"].includes(sm) ? sm : "line";
}

export function selectPerson(id) {
  state.personId = id;
  try { storage()?.setItem("zygos.person", String(id)); } catch { /* private mode */ }
}

export function selectRange(range) {
  state.range = range;
  if (range === "custom") return; // a window is not remembered, only the presets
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

export function selectCharts(n) {
  state.charts = n;
  try { storage()?.setItem("zygos.charts", String(n)); } catch { /* private mode */ }
}
