import test from "node:test";
import assert from "node:assert/strict";
import { DAY, MIN_SPAN, clampWindow, zoomWindow, presetWindow, extentOf, dateValue, parseDateValue } from "../../frontend/js/timewindow.js";

test("clampWindow keeps the span and moves the window into the bounds", () => {
  assert.deepEqual(clampWindow(-10 * DAY, 20 * DAY, 0, 100 * DAY), { from: 0, to: 30 * DAY });
  assert.deepEqual(clampWindow(90 * DAY, 120 * DAY, 0, 100 * DAY), { from: 70 * DAY, to: 100 * DAY });
  assert.deepEqual(clampWindow(0, 500 * DAY, 0, 100 * DAY), { from: 0, to: 100 * DAY });
  assert.equal(clampWindow(5 * DAY, 5 * DAY, 0, 100 * DAY).to - 5 * DAY, MIN_SPAN); // at least a week wide
});

test("presetWindow counts back from the newest measurement", () => {
  const max = 1000 * DAY;
  assert.deepEqual(presetWindow(30, 0, max), { from: 970 * DAY, to: max });
  assert.deepEqual(presetWindow(null, 5 * DAY, max), { from: 5 * DAY, to: max });
  assert.deepEqual(presetWindow(365, 300 * DAY, max), { from: 635 * DAY, to: max });
  assert.deepEqual(presetWindow(365, 900 * DAY, max), { from: 900 * DAY, to: max }); // short history: all of it
});

test("zoomWindow keeps the point under the pointer", () => {
  const w = zoomWindow({ from: 40 * DAY, to: 60 * DAY }, 0.5, 50 * DAY, 0, 100 * DAY);
  assert.deepEqual(w, { from: 45 * DAY, to: 55 * DAY });
  assert.deepEqual(zoomWindow({ from: 40 * DAY, to: 60 * DAY }, 100, 50 * DAY, 0, 100 * DAY), { from: 0, to: 100 * DAY });
});

test("extentOf spans the data and never collapses", () => {
  assert.equal(extentOf([]), null);
  assert.deepEqual(extentOf([5 * DAY, 1 * DAY, 9 * DAY]), { min: DAY, max: 9 * DAY });
  assert.deepEqual(extentOf([10 * DAY]), { min: 9 * DAY, max: 11 * DAY });
});

test("date input values round-trip in local time", () => {
  const ms = parseDateValue("2024-03-09");
  assert.equal(dateValue(ms), "2024-03-09");
  assert.equal(dateValue(parseDateValue("2024-03-09", true)), "2024-03-09");
  assert.equal(parseDateValue("nonsense"), null);
});
