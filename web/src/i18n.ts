import { useSyncExternalStore } from "react";

/**
 * The app's own text in the viewer's language.
 *
 * English is the source: t("Sign out") looks the English text up in the
 * current language's catalog (locales/<code>.json) and falls back to it, so
 * a missing translation shows English, never a key. {name} placeholders are
 * filled from vars. Plurals go through count(n, "song"): the catalog entry
 * "{n} song" holds the language's forms ({ one, few, many, other }, as
 * Intl.PluralRules names them).
 *
 * Rules for the code: pass t() a fixed English string (never one built with
 * `${}`), and call it when rendering, not when a module loads.
 */

export type Plural = Partial<Record<Intl.LDMLPluralRule, string>> & { other: string };
export type Catalog = Record<string, string | Plural>;

const loaders = import.meta.glob<Catalog>("./locales/*.json", { import: "default" });

/** Intl locales per language: dates, numbers and plural rules. */
const INTL: Record<string, string> = {
  en: "en-GB", sk: "sk-SK", cs: "cs-CZ", de: "de-DE", fr: "fr-FR", es: "es-ES", it: "it-IT", pt: "pt-BR", pl: "pl-PL",
  nl: "nl-NL", hu: "hu-HU", ru: "ru-RU", uk: "uk-UA", tr: "tr-TR", zh: "zh-CN", ja: "ja-JP", ko: "ko-KR",
};

/** The languages, in their own names (as the server lists them). */
export const LANGUAGES: { code: string; name: string; english: string }[] = [
  { code: "en", name: "English", english: "English" },
  { code: "sk", name: "Slovenčina", english: "Slovak" },
  { code: "cs", name: "Čeština", english: "Czech" },
  { code: "de", name: "Deutsch", english: "German" },
  { code: "fr", name: "Français", english: "French" },
  { code: "es", name: "Español", english: "Spanish" },
  { code: "it", name: "Italiano", english: "Italian" },
  { code: "pt", name: "Português", english: "Portuguese" },
  { code: "pl", name: "Polski", english: "Polish" },
  { code: "nl", name: "Nederlands", english: "Dutch" },
  { code: "hu", name: "Magyar", english: "Hungarian" },
  { code: "ru", name: "Русский", english: "Russian" },
  { code: "uk", name: "Українська", english: "Ukrainian" },
  { code: "tr", name: "Türkçe", english: "Turkish" },
  { code: "zh", name: "中文", english: "Chinese" },
  { code: "ja", name: "日本語", english: "Japanese" },
  { code: "ko", name: "한국어", english: "Korean" },
];

/** The tag a language's metadata is asked for with ("sk-SK", "pt-BR"). */
export const METADATA_TAGS: Record<string, string> = {
  en: "en-US", sk: "sk-SK", cs: "cs-CZ", de: "de-DE", fr: "fr-FR", es: "es-ES", it: "it-IT", pt: "pt-BR", pl: "pl-PL",
  nl: "nl-NL", hu: "hu-HU", ru: "ru-RU", uk: "uk-UA", tr: "tr-TR", zh: "zh-CN", ja: "ja-JP", ko: "ko-KR",
};

/** The name of a language in a list: "Slovenčina (Slovak)". */
export const languageLabel = (l: { name: string; english: string }) => (l.name === l.english ? l.name : `${l.name} (${l.english})`);

let code = "en";
let catalog: Catalog = {};
let plurals = new Intl.PluralRules(INTL.en);
const listeners = new Set<() => void>();

/** The current language's two-letter code. */
export const language = () => code;

/** The Intl locale of the current language ("sk-SK"; British English for English). */
export const intlLocale = () => INTL[code] ?? INTL.en;

/** The supported language closest to a browser or server tag ("sk-SK" → "sk"), or "". */
export function supported(tag: string | undefined | null): string {
  const c = (tag ?? "").toLowerCase().split("-")[0];
  return LANGUAGES.some((l) => l.code === c) ? c : "";
}

/** The browser's preferred supported language, or "". */
export function browserLanguage(): string {
  for (const tag of navigator.languages ?? [navigator.language]) {
    const c = supported(tag);
    if (c) return c;
  }
  return "";
}

/** Switches the app's language, loading its catalog first. */
export async function setLanguage(next: string): Promise<void> {
  next = supported(next) || "en";
  if (next === code && (next === "en" || Object.keys(catalog).length > 0)) return;
  const load = loaders[`./locales/${next}.json`];
  let loaded: Catalog = {};
  if (next !== "en" && load) {
    try {
      loaded = await load();
    } catch {
      next = "en"; // a missing catalog leaves the app in English
    }
  }
  code = next;
  catalog = loaded;
  plurals = new Intl.PluralRules(intlLocale());
  document.documentElement.lang = code;
  listeners.forEach((l) => l());
}

/** The current language, re-rendering the caller when it changes. */
export function useLanguage(): string {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => code,
  );
}

function fill(s: string, vars?: Record<string, string | number>): string {
  if (!vars) return s;
  return s.replace(/\{(\w+)\}/g, (m, k: string) => (k in vars ? String(vars[k]) : m));
}

/** Translates English text; {name} placeholders are filled from vars. */
export function t(text: string, vars?: Record<string, string | number>): string {
  const v = catalog[text];
  return fill(typeof v === "string" && v !== "" ? v : text, vars);
}

/** Marks English text in a module-level constant as translatable, without
 *  translating it there (the language is not loaded yet): the code shows it
 *  later through t(). The catalog tool collects N_("...") like t("..."). */
export const N_ = (text: string): string => text;

/** "1 song", "4 songs" in the current language (many: irregular English plurals). */
export function count(n: number, one: string, many = one + "s"): string {
  const num = n.toLocaleString(intlLocale());
  const entry = catalog[`{n} ${one}`];
  if (entry && typeof entry === "object") {
    const form = entry[plurals.select(n)] ?? entry.other;
    return form.replace("{n}", num);
  }
  return `${num} ${n === 1 ? one : many}`;
}
