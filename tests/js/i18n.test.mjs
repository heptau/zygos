import test from "node:test";
import assert from "node:assert/strict";
import { setCatalog, t, tn, pluralForm, applyDOM, formatNumber, formatDateTime, getLanguage } from "../../frontend/i18n.js";

const cs = {
  "common.save": "Uložit",
  "status.last_packet": "Poslední paket před {seconds} s",
  "unassigned.count.one": "{n} nepřiřazené měření",
  "unassigned.count.few": "{n} nepřiřazená měření",
  "unassigned.count.other": "{n} nepřiřazených měření",
  "person.age.other": "{n} let",
};

test("t interpolates and reports missing keys", () => {
  setCatalog("cs", cs);
  assert.equal(getLanguage(), "cs");
  assert.equal(t("common.save"), "Uložit");
  assert.equal(t("status.last_packet", { seconds: 12 }), "Poslední paket před 12 s");
  assert.equal(t("status.last_packet"), "Poslední paket před {seconds} s"); // placeholder stays visible
  assert.equal(t("status.last_packet", { seconds: "{x}", x: "boom" }), "Poslední paket před {x} s"); // one pass
  const warnings = [];
  const warn = console.warn;
  console.warn = (m) => warnings.push(m);
  assert.equal(t("no.such.key"), "no.such.key");
  console.warn = warn;
  assert.equal(warnings.length, 1);
});

test("plural forms follow the Go rules", () => {
  const expected = { 0: "other", 1: "one", 2: "few", 4: "few", 5: "other", 11: "other", 21: "other", 100: "other" };
  for (const [n, form] of Object.entries(expected)) assert.equal(pluralForm("cs", Number(n)), form, `cs ${n}`);
  assert.equal(pluralForm("en", 1), "one");
  assert.equal(pluralForm("en", 0), "other");
  assert.equal(pluralForm("en", 2), "other");
  assert.equal(pluralForm("xx", 1), "one");
  const pl = { 0: "other", 1: "one", 2: "few", 4: "few", 5: "other", 12: "other", 14: "other", 22: "few", 112: "other" };
  for (const [n, form] of Object.entries(pl)) assert.equal(pluralForm("pl", Number(n)), form, `pl ${n}`);
  assert.equal(pluralForm("fr", 0), "one");
  assert.equal(pluralForm("fr", 1), "one");
  assert.equal(pluralForm("fr", 2), "other");
  assert.equal(pluralForm("de", 0), "other");

  setCatalog("cs", cs);
  assert.equal(tn("unassigned.count", 1), "1 nepřiřazené měření");
  assert.equal(tn("unassigned.count", 3), "3 nepřiřazená měření");
  assert.equal(tn("unassigned.count", 0), "0 nepřiřazených měření");
  assert.equal(tn("unassigned.count", 7), "7 nepřiřazených měření");
  assert.equal(tn("person.age", 3), "3 let"); // a missing form falls back to .other
});

test("applyDOM translates text and attributes", () => {
  setCatalog("cs", { "common.save": "Uložit", "common.copy": "Kopírovat" });
  const make = (attrs) => {
    const el = { attrs: { ...attrs }, textContent: "", getAttribute(n) { return this.attrs[n]; }, setAttribute(n, v) { this.attrs[n] = v; } };
    return el;
  };
  const a = make({ "data-i18n": "common.save" });
  const b = make({ "data-i18n-title": "common.copy", "data-i18n-placeholder": "common.save" });
  const root = {
    querySelectorAll(sel) {
      const attr = sel.slice(1, -1);
      return [a, b].filter((el) => attr in el.attrs);
    },
  };
  applyDOM(root);
  assert.equal(a.textContent, "Uložit");
  assert.equal(b.attrs.title, "Kopírovat");
  assert.equal(b.attrs.placeholder, "Uložit");
});

test("number and date formats follow the language", () => {
  setCatalog("cs", {});
  assert.equal(formatNumber(1.5, 1), "1,5");
  assert.equal(formatNumber(1234.56, 1).replace(/\s/g, " "), "1 234,6");
  assert.equal(formatNumber(null), "-");
  assert.equal(formatNumber(NaN), "-");
  setCatalog("en", {});
  assert.equal(formatNumber(1.5, 1), "1.5");
  assert.equal(formatNumber(70, 2), "70.00");
  assert.match(formatDateTime("2026-05-01T07:30:00Z"), /2026/);
});
