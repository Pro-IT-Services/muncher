// The few newer built-ins the app or its libraries use that Samsung's 2019 TVs (Chromium 63)
// lack. Each is added only when missing. Written here rather than taken from a polyfill
// package, so the app has no extra dependency.

/* eslint-disable @typescript-eslint/no-explicit-any */
const g: any = typeof self !== "undefined" ? self : window;

if (typeof g.globalThis === "undefined") g.globalThis = g;

if (!(Object as any).fromEntries) {
  (Object as any).fromEntries = (entries: Iterable<[PropertyKey, unknown]>) => {
    const o: Record<PropertyKey, unknown> = {};
    for (const [k, v] of entries) o[k as string] = v;
    return o;
  };
}

if (!(Array.prototype as any).flat) {
  Object.defineProperty(Array.prototype, "flat", {
    configurable: true,
    writable: true,
    value: function flat(this: unknown[], depth = 1): unknown[] {
      return depth < 1
        ? this.slice()
        : this.reduce<unknown[]>((acc, v) => acc.concat(Array.isArray(v) ? (v as any).flat(depth - 1) : v), []);
    },
  });
}

if (!(Array.prototype as any).flatMap) {
  Object.defineProperty(Array.prototype, "flatMap", {
    configurable: true,
    writable: true,
    value: function flatMap(this: unknown[], f: (v: unknown, i: number, a: unknown[]) => unknown) {
      return (this.map(f) as any).flat(1);
    },
  });
}

if (typeof g.queueMicrotask !== "function") {
  g.queueMicrotask = (cb: () => void) => Promise.resolve().then(cb);
}

export {};
