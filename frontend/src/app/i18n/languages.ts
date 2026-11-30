// The interface languages. English is the source
// language and the default. The same list lives in the backend
// (internal/httpapi/language.go) and in migration 0030's checks — a new
// language touches all three, plus one catalog file here.
export const LANGUAGES = ["en", "de", "es"] as const;
export type Language = (typeof LANGUAGES)[number];

export const DEFAULT_LANGUAGE: Language = "en";

// Each language in its own language, never translated: a person who cannot read
// the current interface language must still find their own.
export const LANGUAGE_NAMES: Record<Language, string> = {
  en: "English",
  de: "Deutsch",
  es: "Español",
};

export function isLanguage(value: unknown): value is Language {
  return LANGUAGES.some((l) => l === value);
}

// The first supported language of the browser's preference list, if any.
export function browserLanguage(
  preferred: readonly string[] = navigator.languages,
): Language | null {
  for (const tag of preferred) {
    const base = tag.toLowerCase().split("-")[0];
    if (isLanguage(base)) return base;
  }
  return null;
}
