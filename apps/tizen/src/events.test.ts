import assert from "node:assert/strict";
import { test } from "node:test";
import { SseParser } from "./events.ts";

test("events end at a blank line", () => {
  const p = new SseParser();
  assert.deepEqual(p.feed('retry: 3000\n\nevent: hello\ndata: {"user":"u1"}\n\n'), [{ event: "hello", data: '{"user":"u1"}' }]);
});

test("events can arrive in pieces", () => {
  const p = new SseParser();
  assert.deepEqual(p.feed("event: annou"), []);
  assert.deepEqual(p.feed('ncement\ndata: {"id":"n1",'), []);
  assert.deepEqual(p.feed('"title":"Hi"}\n'), []);
  assert.deepEqual(p.feed("\n"), [{ event: "announcement", data: '{"id":"n1","title":"Hi"}' }]);
});

test("comments are skipped and data lines join", () => {
  const p = new SseParser();
  assert.deepEqual(p.feed(": ping\n\ndata: one\ndata: two\n\n"), [{ event: "message", data: "one\ntwo" }]);
});

test("CR LF line ends, also split between pieces", () => {
  const p = new SseParser();
  assert.deepEqual(p.feed("event: a\r\ndata: 1\r"), []);
  assert.deepEqual(p.feed("\n\r\n"), [{ event: "a", data: "1" }]);
});

test("an event without data is dropped, and the name doesn't carry over", () => {
  const p = new SseParser();
  assert.deepEqual(p.feed("event: x\n\ndata: y\n\n"), [{ event: "message", data: "y" }]);
});
