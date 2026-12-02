// The count of unassigned measurements in the menu.
import { api } from "./api.js";

export async function refreshBadge() {
  const badge = document.getElementById("badge-unassigned");
  try {
    const n = await api.QueueSize();
    badge.textContent = String(n);
    badge.hidden = n === 0;
  } catch { /* the backend is not ready yet */ }
}
