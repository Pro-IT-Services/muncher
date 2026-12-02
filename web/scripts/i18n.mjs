#!/usr/bin/env node
// i18n.mjs: the app's translatable text, and the state of each language's catalog.
//
//   node scripts/i18n.mjs keys            every English string in t(), N_() and count() calls, as JSON
//   node scripts/i18n.mjs check           per catalog: missing and unused entries (exit 1 if any is missing)
//   node scripts/i18n.mjs check sk cs     only these languages
//
// Catalogs are src/locales/<code>.json: { "English text": "translation" }, and for
// plurals { "{n} song": { "one": "{n} skladba", "few": "{n} skladby", "other": "{n} skladieb" } }.
import { readFileSync, readdirSync, statSync } from "node:fs";
import { join, dirname } from "node:path";
import { fileURLToPath } from "node:url";

const root = join(dirname(fileURLToPath(import.meta.url)), "..", "src");

function sources(dir) {
  const out = [];
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) {
      if (name !== "locales") out.push(...sources(p));
    } else if (/\.(ts|tsx)$/.test(name) && name !== "i18n.ts") {
      out.push(p);
    }
  }
  return out;
}

const str = String.raw`"((?:[^"\\]|\\.)*)"`;
const tRE = new RegExp(String.raw`\b(?:t|N_)\(\s*` + str, "g");
const countRE = new RegExp(String.raw`\bcount\([^,()]+(?:\([^()]*\))?[^,()]*,\s*` + str + String.raw`(?:\s*,\s*` + str + ")?", "g");
const unescape = (s) => JSON.parse(`"${s}"`);

/** keys: English text → "text" | { plural: [one, other] } */
export function collect() {
  const keys = new Map();
  for (const file of sources(root)) {
    const src = readFileSync(file, "utf8");
    for (const m of src.matchAll(tRE)) keys.set(unescape(m[1]), { kind: "text" });
    for (const m of src.matchAll(countRE)) {
      const one = unescape(m[1]);
      const many = m[2] !== undefined ? unescape(m[2]) : one + "s";
      keys.set(`{n} ${one}`, { kind: "plural", one: `{n} ${one}`, other: `{n} ${many}` });
    }
  }
  return new Map([...keys.entries()].sort(([a], [b]) => a.localeCompare(b)));
}

const [cmd = "check", ...langs] = process.argv.slice(2);
const keys = collect();

if (cmd === "keys") {
  const out = {};
  for (const [k, v] of keys) out[k] = v.kind === "plural" ? { one: v.one, other: v.other } : k;
  process.stdout.write(JSON.stringify(out, null, 2) + "\n");
} else if (cmd === "check") {
  const dir = join(root, "locales");
  const files = readdirSync(dir).filter((f) => f.endsWith(".json") && (langs.length === 0 || langs.includes(f.slice(0, -5))));
  let missingAny = false;
  console.log(`${keys.size} strings in the code`);
  for (const f of files.sort()) {
    const cat = JSON.parse(readFileSync(join(dir, f), "utf8"));
    const missing = [...keys.keys()].filter((k) => cat[k] === undefined || cat[k] === "");
    const unused = Object.keys(cat).filter((k) => !keys.has(k));
    const badPlural = [...keys.entries()].filter(([k, v]) => v.kind === "plural" && cat[k] !== undefined && (typeof cat[k] !== "object" || !cat[k].other));
    const badVars = [...keys.keys()].filter((k) => {
      const v = cat[k];
      const want = (k.match(/\{\w+\}/g) ?? []).sort().join();
      const texts = typeof v === "string" ? [v] : v && typeof v === "object" ? Object.values(v) : [];
      return texts.some((x) => (x.match(/\{\w+\}/g) ?? []).sort().join() !== want);
    });
    missingAny ||= missing.length > 0 || badPlural.length > 0 || badVars.length > 0;
    console.log(`${f}: ${missing.length} missing, ${unused.length} unused, ${badPlural.length} bad plurals, ${badVars.length} with wrong {placeholders}`);
    for (const k of [...missing.slice(0, 10)]) console.log(`  missing: ${k}`);
    for (const k of badVars.slice(0, 10)) console.log(`  placeholders differ: ${k}`);
  }
  process.exit(missingAny ? 1 : 0);
} else {
  console.error("usage: node scripts/i18n.mjs keys|check [languages]");
  process.exit(2);
}
