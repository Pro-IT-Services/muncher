import assert from "node:assert/strict";
import { test } from "node:test";
import { AUTO, ceilingOf, currentId, LADDER, levelOf, lowerQuality, offeredQualities, ORIGINAL, qualityLabel, StallWatch, withinCeiling } from "./quality.ts";

test("old saved ids map to the server's", () => {
  assert.equal(currentId("1080p8"), "1080p");
  assert.equal(currentId("720p4"), "720p");
  assert.equal(currentId("720p2"), "720p-low");
  assert.equal(currentId("480p1"), "480p");
  assert.equal(currentId("auto"), "auto");
  assert.equal(levelOf("720p2")?.id, "720p-low");
  assert.equal(levelOf(""), ORIGINAL);
  assert.equal(levelOf(undefined), null);
  assert.equal(levelOf("4k"), null);
});

test("the ladder keeps its labels", () => {
  assert.deepEqual(
    LADDER.map((q) => [q.id, q.label]),
    [
      ["1080p", "1080p · 8 Mbit/s"],
      ["720p", "720p · 4 Mbit/s"],
      ["720p-low", "720p · 2 Mbit/s"],
      ["480p", "480p · 1 Mbit/s"],
    ],
  );
});

test("the ceiling follows the connection", () => {
  const prefs = { maxQualityHome: "1080p", maxQualityAway: "720p-low" };
  assert.equal(ceilingOf({ ...prefs, homeNetwork: true })?.id, "1080p");
  assert.equal(ceilingOf({ ...prefs, homeNetwork: false })?.id, "720p-low");
  assert.equal(ceilingOf({ homeNetwork: true, maxQualityHome: "" }), null);
  assert.equal(ceilingOf(null), null);
});

test("levels above the ceiling are not offered", () => {
  const ids = (p: Parameters<typeof offeredQualities>[0]) => offeredQualities(p).map((q) => q.id);
  assert.deepEqual(ids(null), ["auto", "original", "1080p", "720p", "720p-low", "480p"]);
  assert.deepEqual(ids({ homeNetwork: false, maxQualityAway: "720p" }), ["auto", "720p", "720p-low", "480p"]);
  assert.deepEqual(ids({ homeNetwork: true, maxQualityHome: "original", maxQualityAway: "480p" }), ["auto", "original", "1080p", "720p", "720p-low", "480p"]);
});

test("a chosen level above the ceiling plays at the ceiling", () => {
  const away = { homeNetwork: false, maxQualityAway: "720p" };
  assert.equal(withinCeiling(ORIGINAL, away).id, "720p");
  assert.equal(withinCeiling(LADDER[3], away).id, "480p");
  assert.equal(withinCeiling(AUTO, away).id, "auto");
});

test("Auto shows the level it plays at", () => {
  assert.equal(qualityLabel(AUTO, null), "Auto");
  assert.equal(qualityLabel(AUTO, levelOf("720p")), "Auto (720p · 4 Mbit/s)");
  assert.equal(qualityLabel(ORIGINAL, levelOf("720p")), "Original");
});

test("Auto steps down from where it started", () => {
  assert.equal(lowerQuality(null, 0)?.id, "1080p");
  assert.equal(lowerQuality(ORIGINAL, 6_000_000)?.id, "720p");
  assert.equal(lowerQuality(levelOf("720p"), 0)?.id, "720p-low");
  assert.equal(lowerQuality(levelOf("720p"), 100_000_000)?.id, "720p-low");
  assert.equal(lowerQuality(levelOf("1080p"), 500_000)?.id, "480p");
  assert.equal(lowerQuality(levelOf("480p"), 0), null);
});

test("two stalls within a minute lower the quality", () => {
  const w = new StallWatch();
  w.started(0);
  assert.equal(w.update(true, 1000), false); // within the grace after a start
  assert.equal(w.update(false, 6000), false);
  assert.equal(w.update(true, 10_000), false); // the first stall
  assert.equal(w.update(false, 11_000), false);
  assert.equal(w.update(true, 30_000), true); // the second within a minute
});

test("stalls a minute apart don't count together", () => {
  const w = new StallWatch();
  w.started(0);
  assert.equal(w.update(true, 10_000), false);
  assert.equal(w.update(false, 11_000), false);
  assert.equal(w.update(true, 80_000), false);
});

test("one long stall lowers the quality", () => {
  const w = new StallWatch();
  w.started(0);
  assert.equal(w.update(true, 10_000), false);
  assert.equal(w.update(true, 15_000), false);
  assert.equal(w.update(true, 16_000), true);
});

test("a reset forgets earlier stalls", () => {
  const w = new StallWatch();
  w.started(0);
  w.update(true, 10_000);
  w.update(false, 11_000);
  w.reset(12_000);
  assert.equal(w.update(true, 20_000), false);
});
