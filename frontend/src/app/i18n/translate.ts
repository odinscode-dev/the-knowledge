import type { en } from "./catalog/en";
import type { Message } from "./catalog/types";
import { LANGUAGES, type Language } from "./languages";

export type MessageKey = keyof typeof en;
export type Params = Record<string, string | number>;

type Catalog = Record<MessageKey, Message>;

// A catalog is a chunk of its own, loaded when its language is first used: a person reads one
// language, so the other two never travel. All three have exactly the same keys (a type and a
// test see to that), so a loaded catalog needs no fallback.
const CATALOGS = new Map<Language, Catalog>();

const LOADERS: Record<Language, () => Promise<Catalog>> = {
  en: () => import("./catalog/en").then((m) => m.en),
  de: () => import("./catalog/de").then((m) => m.de),
  es: () => import("./catalog/es").then((m) => m.es),
};

/** Loads the catalog of a language; `translate` shows keys until its language is loaded. */
export async function loadCatalog(language: Language): Promise<void> {
  if (CATALOGS.has(language)) return;
  CATALOGS.set(language, await LOADERS[language]());
}

// BCP 47 tag handed to Intl for each language (dates, numbers, plural rules).
export const LOCALES: Record<Language, string> = { en: "en", de: "de-DE", es: "es-ES" };

const pluralRules = new Map<Language, Intl.PluralRules>(
  LANGUAGES.map((l) => [l, new Intl.PluralRules(LOCALES[l])]),
);

function fill(template: string, params: Params | undefined): string {
  if (params === undefined) return template;
  return template.replace(/\{(\w+)\}/g, (whole, name: string) =>
    name in params ? String(params[name]) : whole,
  );
}

// The text for key in a language. A message with plural forms picks the form
// for params.count by the language's own rules (Intl.PluralRules). A key that
// somehow has no entry shows the key itself, never nothing.
export function translate(language: Language, key: MessageKey, params?: Params): string {
  const message = CATALOGS.get(language)?.[key];
  return message === undefined ? key : render(language, message, params);
}

// Fills one message: plural form by params.count, then the placeholders.
export function render(language: Language, message: Message, params?: Params): string {
  if (typeof message === "string") return fill(message, params);
  const count = params?.["count"];
  const form = typeof count === "number" ? pluralRules.get(language)?.select(count) : undefined;
  return fill((form !== undefined ? message[form] : undefined) ?? message.other, params);
}

// Whether a string built at runtime (e.g. "admin.audit.sentence." + type) names
// a message, so an unknown one can fall back instead of showing a bare key.
export function isMessageKey(key: string): key is MessageKey {
  for (const catalog of CATALOGS.values()) return Object.hasOwn(catalog, key);
  return false;
}
