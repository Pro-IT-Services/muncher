import { useCallback, useEffect, useRef } from "react";
import { Keys } from "./platform";

// Moving focus with a TV remote. Everything that can take focus has a data-focus attribute
// (and tabIndex -1). Left and right stay in the same row; up and down go to the nearest row
// and the item closest under or over the current one. A container with data-group remembers
// its last focused item and returns to it (or to its data-default item) when focus comes back.
// A container with data-trap (a panel or dialog) keeps focus inside it while it is open.
// An element with data-longpress also answers OK held down: it gets a "longpress" event after
// LONG_PRESS_MS instead of a click (a short press still clicks, on release).

export type Dir = "left" | "right" | "up" | "down";
type Handler = (code: number, e: KeyboardEvent) => boolean;

const handlers: Handler[] = [];
const remembered = new WeakMap<Element, HTMLElement>();
let backHandler: () => void = () => {};

function visible(el: HTMLElement) {
  if (!el.isConnected || el.offsetParent === null) return false;
  const r = el.getBoundingClientRect();
  return r.width > 0 && r.height > 0;
}

function scope(): ParentNode {
  const traps = document.querySelectorAll<HTMLElement>("[data-trap]");
  return traps.length ? traps[traps.length - 1] : document;
}

export function focusables(root: ParentNode = scope()): HTMLElement[] {
  return Array.prototype.filter.call(root.querySelectorAll<HTMLElement>("[data-focus]"), visible) as HTMLElement[];
}

export function focusEl(el: HTMLElement | null | undefined): boolean {
  if (!el) return false;
  el.focus({ preventScroll: true });
  reveal(el);
  const group = el.closest("[data-group]");
  if (group) remembered.set(group, el);
  return true;
}

/** Scrolls the nearest scrolling containers so the element and a margin around it show. */
function reveal(el: HTMLElement) {
  const margin = 96;
  let node = el.parentElement;
  while (node) {
    if (node.hasAttribute("data-scroll-x")) {
      const c = node.getBoundingClientRect();
      const r = el.getBoundingClientRect();
      if (r.left < c.left + margin) node.scrollLeft -= c.left + margin - r.left;
      else if (r.right > c.right - margin) node.scrollLeft += r.right - (c.right - margin);
    }
    if (node.hasAttribute("data-scroll-y")) {
      const c = node.getBoundingClientRect();
      const r = el.getBoundingClientRect();
      const top = Number(node.getAttribute("data-scroll-y")) || margin;
      if (r.top < c.top + top) node.scrollTop -= c.top + top - r.top;
      else if (r.bottom > c.bottom - margin) node.scrollTop += r.bottom - (c.bottom - margin);
    }
    node = node.parentElement;
  }
}

function enterGroup(target: HTMLElement, from: HTMLElement | null): HTMLElement {
  const group = target.closest("[data-group]");
  if (!group || (from && group.contains(from))) return target;
  const last = remembered.get(group);
  if (last && last.isConnected && visible(last)) return last;
  const def = group.querySelector<HTMLElement>("[data-default]");
  return def && visible(def) ? def : target;
}

export function move(dir: Dir): boolean {
  const all = focusables();
  const cur = document.activeElement as HTMLElement | null;
  if (!cur || !all.includes(cur)) return focusEl(all[0]);
  const r = cur.getBoundingClientRect();
  const cx = r.left + r.width / 2;
  const cy = r.top + r.height / 2;
  let best: HTMLElement | null = null;
  let bestScore = Infinity;
  if (dir === "left" || dir === "right") {
    // Same row only: the candidate must overlap the current item vertically.
    for (const el of all) {
      if (el === cur) continue;
      const e = el.getBoundingClientRect();
      const overlap = Math.min(e.bottom, r.bottom) - Math.max(e.top, r.top);
      if (overlap <= Math.min(e.height, r.height) * 0.3) continue;
      const gap = dir === "right" ? e.left - r.right : r.left - e.right;
      const ahead = dir === "right" ? e.left + e.width / 2 > cx + 1 : e.left + e.width / 2 < cx - 1;
      if (!ahead) continue;
      const score = Math.max(gap, 0) + Math.abs(e.top + e.height / 2 - cy) * 0.1;
      if (score < bestScore) { bestScore = score; best = el; }
    }
  } else {
    // The nearest row first, then the item closest in x within it. Up and down stay on their
    // side: in the rail, or in the screen next to it.
    let nearest = Infinity;
    const ahead: { el: HTMLElement; gap: number; dx: number }[] = [];
    const inRail = !!cur.closest("[data-left-edge]");
    for (const el of all) {
      if (el === cur || !!el.closest("[data-left-edge]") !== inRail) continue;
      const e = el.getBoundingClientRect();
      const ecy = e.top + e.height / 2;
      if (dir === "down" ? ecy <= cy + 1 : ecy >= cy - 1) continue;
      const gap = Math.max(dir === "down" ? e.top - r.bottom : r.top - e.bottom, 0);
      const overlapX = Math.min(e.right, r.right) - Math.max(e.left, r.left);
      const dx = overlapX > 0 ? 0 : Math.min(Math.abs(e.left - r.right), Math.abs(r.left - e.right));
      ahead.push({ el, gap, dx });
      nearest = Math.min(nearest, gap);
    }
    for (const c of ahead) {
      if (c.gap > nearest + 40) continue;
      const score = c.dx + Math.abs(c.el.getBoundingClientRect().left - r.left) * 0.01;
      if (score < bestScore) { bestScore = score; best = c.el; }
    }
  }
  if (!best) {
    // The rail (data-left-edge) is reached with Left from anywhere on the screen, and Right
    // from the rail goes back to where focus was in the screen (data-main).
    const root = scope();
    if (dir === "left" && !cur.closest("[data-left-edge]")) {
      const rail = root.querySelector<HTMLElement>("[data-left-edge]");
      const first = rail ? focusables(rail)[0] : undefined;
      if (first) return focusEl(enterGroup(first, cur));
    }
    if (dir === "right" && cur.closest("[data-left-edge]")) {
      const main = root.querySelector<HTMLElement>("[data-main]");
      const first = main ? focusables(main)[0] : undefined;
      if (first) return focusEl(enterGroup(first, cur));
    }
    return false;
  }
  return focusEl(enterGroup(best, cur));
}

/** The key of the focused element (data-key), to come back to it after Back. */
export function focusedKey(): string | undefined {
  return (document.activeElement as HTMLElement | null)?.dataset?.key;
}

/** Focuses the element with this key, else the data-default one, else the first. */
export function restoreFocus(key?: string, root: ParentNode = scope()) {
  const list = focusables(root);
  const byKey = key ? list.find((el) => el.dataset.key === key) : undefined;
  focusEl(byKey ?? list.find((el) => el.hasAttribute("data-default")) ?? list[0]);
}

export function setBackHandler(h: () => void) {
  backHandler = h;
}

/** A screen's own keys, tried before moving focus; returns true when it used the key. */
export function useKeys(handler: Handler, active = true) {
  useEffect(() => {
    if (!active) return;
    handlers.push(handler);
    return () => {
      const i = handlers.lastIndexOf(handler);
      if (i >= 0) handlers.splice(i, 1);
    };
  }, [handler, active]);
}

/** Back closes what is open (a dialog, a sign-in step) instead of leaving the screen. */
export function useBack(onBack: () => void, active = true) {
  const latest = useRef(onBack);
  latest.current = onBack;
  useKeys(
    useCallback((code: number) => {
      const typing = (document.activeElement as HTMLElement | null)?.tagName === "INPUT";
      if (code !== Keys.back && code !== Keys.escape && (code !== Keys.backspace || typing)) return false;
      latest.current();
      return true;
    }, []),
    active,
  );
}

const upHandlers: Handler[] = [];

/** A screen's handling of released keys (holding a key to scrub, for example). */
export function useKeyUp(handler: Handler, active = true) {
  useEffect(() => {
    if (!active) return;
    upHandlers.push(handler);
    return () => {
      const i = upHandlers.lastIndexOf(handler);
      if (i >= 0) upHandlers.splice(i, 1);
    };
  }, [handler, active]);
}

/** In a text field, Left at the start of the text or Right at its end leaves the field. */
function atEdge(dir: Dir): boolean {
  const input = document.activeElement as HTMLInputElement;
  const len = input.value.length;
  const start = input.selectionStart ?? 0;
  const end = input.selectionEnd ?? len;
  return dir === "left" ? start === 0 && end === 0 : start === len && end === len;
}

/** How long OK is held down before it counts as a long press. */
export const LONG_PRESS_MS = 600;

/** OK pressed on an element that answers a long press, until it is let go or the long press fired. */
let press: { el: HTMLElement; timer: number; fired: boolean; last: number } | null = null;

function endPress() {
  if (press) clearTimeout(press.timer);
  press = null;
}

/**
 * Remotes repeat a held key: while OK is held after going down on an element with
 * data-longpress, its repeats belong to that press, even once a long press has opened something
 * else (they must not click it). A down after a pause is a new press, in case a release was lost.
 */
function heldDown(repeat: boolean): boolean {
  if (!press) return false;
  const now = Date.now();
  if (repeat || now - press.last < 400) {
    press.last = now;
    return true;
  }
  endPress();
  return false;
}

/** OK went down on an element with data-longpress: a long press unless it is let go first. */
function pressDown(el: HTMLElement) {
  const now = Date.now();
  const p = {
    el,
    fired: false,
    last: now,
    timer: window.setTimeout(() => {
      p.fired = true;
      if (document.activeElement === el) el.dispatchEvent(new CustomEvent("longpress"));
    }, LONG_PRESS_MS),
  };
  press = p;
}

/** OK let go: a press that didn't become a long press is a click. */
function pressUp(): boolean {
  if (!press) return false;
  const p = press;
  endPress();
  if (!p.fired && document.activeElement === p.el) p.el.click();
  return true;
}

export function startNav() {
  document.addEventListener(
    "keyup",
    (e) => {
      if (e.keyCode === Keys.enter && pressUp()) {
        e.preventDefault();
        return;
      }
      for (let i = upHandlers.length - 1; i >= 0; i--) {
        if (upHandlers[i](e.keyCode, e)) {
          e.preventDefault();
          return;
        }
      }
    },
    true,
  );
  document.addEventListener(
    "keydown",
    (e) => {
      const code = e.keyCode;
      const typing = (document.activeElement as HTMLElement | null)?.tagName === "INPUT";
      // Any other key ends a held OK without a click.
      if (press && code !== Keys.enter) endPress();
      for (let i = handlers.length - 1; i >= 0; i--) {
        if (handlers[i](code, e)) {
          e.preventDefault();
          return;
        }
      }
      const dir: Dir | null = code === Keys.left ? "left" : code === Keys.right ? "right" : code === Keys.up ? "up" : code === Keys.down ? "down" : null;
      if (dir && !(typing && (dir === "left" || dir === "right") && !atEdge(dir))) {
        e.preventDefault();
        move(dir);
        return;
      }
      if (code === Keys.enter && !typing) {
        e.preventDefault();
        if (heldDown(e.repeat)) return;
        const el = document.activeElement as HTMLElement | null;
        if (el && el.hasAttribute("data-longpress")) pressDown(el);
        else el?.click();
        return;
      }
      if (code === Keys.back || code === Keys.escape || (code === Keys.backspace && !typing)) {
        e.preventDefault();
        backHandler();
      }
    },
    true,
  );
}
