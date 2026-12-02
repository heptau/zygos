import test from "node:test";
import assert from "node:assert/strict";
import { clipSeries } from "../../frontend/js/charts.js";

test("clipSeries spans the whole window with interpolated edges", () => {
  const monthly = [{ t: 0, v: 10 }, { t: 100, v: 20 }, { t: 200, v: 30 }];
  assert.deepEqual(clipSeries(monthly, 120, 180), [{ t: 120, v: 22 }, { t: 180, v: 28 }]);
  assert.deepEqual(clipSeries(monthly, 50, null), [{ t: 50, v: 15 }, { t: 100, v: 20 }, { t: 200, v: 30 }]);
});

test("clipSeries does not invent points outside the series", () => {
  const pts = [{ t: 100, v: 1 }, { t: 200, v: 2 }];
  assert.deepEqual(clipSeries(pts, 0, null), [{ t: 100, v: 1 }, { t: 200, v: 2 }]);
});

import { movingAverage } from "../../frontend/js/charts.js";

test("movingAverage averages over a time window", () => {
  const day = 864e5;
  const pts = [{ t: 0, v: 80 }, { t: day, v: 82 }, { t: 2 * day, v: 81 }, { t: 10 * day, v: 70 }];
  const avg = movingAverage(pts, 3);
  assert.deepEqual(avg.map((p) => p.v), [80, 81, 81, 70]); // the last one has nothing else within 3 days
  assert.deepEqual(movingAverage(pts.slice(0, 2), 3), []); // too few points
});
