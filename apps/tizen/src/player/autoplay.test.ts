import assert from "node:assert/strict";
import { test } from "node:test";
import { advanced, arrived, episodesInARow, interrupted, nextLabel, shouldAskStillWatching, skipSeconds, stillWatchingAfter } from "./autoplay.ts";

test("still watching asks after the set number of episodes in a row", () => {
  assert.equal(shouldAskStillWatching(3, 0), false);
  assert.equal(shouldAskStillWatching(3, 1), false);
  assert.equal(shouldAskStillWatching(3, 2), true);
  assert.equal(shouldAskStillWatching(1, 0), true);
  assert.equal(shouldAskStillWatching(0, 50), false); // 0 never asks
});

test("missing or odd preferences decode to the defaults", () => {
  assert.equal(stillWatchingAfter(null), 3);
  assert.equal(stillWatchingAfter({}), 3);
  assert.equal(stillWatchingAfter({ stillWatchingAfter: 0 }), 0);
  assert.equal(stillWatchingAfter({ stillWatchingAfter: 99 }), 20);
  assert.deepEqual(skipSeconds(null), { back: 10, forward: 10 });
  assert.deepEqual(skipSeconds({ skipBackSeconds: 15, skipForwardSeconds: 30 }), { back: 15, forward: 30 });
  assert.deepEqual(skipSeconds({ skipBackSeconds: 1, skipForwardSeconds: 600 }), { back: 5, forward: 60 });
});

test("only the countdown carries the count to the next episode", () => {
  arrived("a");
  assert.equal(episodesInARow(), 0);
  advanced("b");
  arrived("b");
  assert.equal(episodesInARow(), 1);
  advanced("c");
  arrived("c");
  assert.equal(episodesInARow(), 2);
  // Opened some other way: the count starts again.
  arrived("x");
  assert.equal(episodesInARow(), 0);
});

test("a key press starts the count again", () => {
  arrived("a");
  advanced("b");
  arrived("b");
  interrupted();
  assert.equal(episodesInARow(), 0);
});

test("the next episode's label", () => {
  assert.equal(nextLabel({ id: "1", kind: "episode", parentIndexNumber: 1, indexNumber: 2, title: "The Return" }), "S1:E2 · The Return");
  assert.equal(nextLabel({ id: "1", kind: "episode", parentIndexNumber: 1, indexNumber: 2 }), "S1:E2");
});
