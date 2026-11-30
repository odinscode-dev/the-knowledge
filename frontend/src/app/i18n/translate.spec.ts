import { beforeAll, describe, expect, it } from "vitest";
import { de } from "./catalog/de";
import { en } from "./catalog/en";
import { es } from "./catalog/es";
import { browserLanguage, LANGUAGES } from "./languages";
import { loadCatalog, render, translate } from "./translate";

beforeAll(async () => {
  await Promise.all(LANGUAGES.map(loadCatalog));
});

describe("catalogs", () => {
  it("de and es have exactly the keys of en, none of them empty", () => {
    const keys = Object.keys(en).sort();
    for (const [name, catalog] of [
      ["de", de],
      ["es", es],
    ] as const) {
      expect(Object.keys(catalog).sort(), name).toEqual(keys);
      const messages = new Map(Object.entries(catalog));
      for (const key of keys) {
        expect(messages.get(key), `${name}:${key}`).not.toBe("");
      }
    }
  });

  it("keeps the placeholders of the source in every language", () => {
    const placeholders = (m: unknown) =>
      JSON.stringify(m)
        .match(/\{\w+\}/g)
        ?.sort()
        .join(",") ?? "";
    for (const [key, message] of Object.entries(en)) {
      for (const catalog of [de, es] as const) {
        expect(placeholders(new Map(Object.entries(catalog)).get(key)), key).toBe(
          placeholders(message),
        );
      }
    }
  });
});

describe("translate", () => {
  it("fills placeholders and falls back to the key for an unknown one", () => {
    expect(translate("en", "language.default", { language: "English" })).toBe("Default (English)");
    expect(translate("de", "language.default", { language: "Deutsch" })).toBe("Standard (Deutsch)");
    // @ts-expect-error a key that does not exist
    expect(translate("en", "no.such.key")).toBe("no.such.key");
  });

  it("leaves an unfilled placeholder visible instead of hiding it", () => {
    expect(translate("en", "language.default")).toBe("Default ({language})");
  });

  it("knows every language", () => {
    for (const l of LANGUAGES) expect(translate(l, "menu.language").length).toBeGreaterThan(0);
  });
});

describe("browserLanguage", () => {
  it("takes the first supported language of the preference list", () => {
    expect(browserLanguage(["fr-FR", "es-MX", "de"])).toBe("es");
    expect(browserLanguage(["de-AT"])).toBe("de");
    expect(browserLanguage(["fr", "ja"])).toBeNull();
  });
});

describe("plurals", () => {
  const files = { one: "{count} file", other: "{count} files" };
  it("picks the form by the language's rules", () => {
    expect(render("en", files, { count: 1 })).toBe("1 file");
    expect(render("en", files, { count: 0 })).toBe("0 files");
    expect(render("es", files, { count: 2 })).toBe("2 files");
    expect(render("de", { one: "{count} Datei", other: "{count} Dateien" }, { count: 1 })).toBe(
      "1 Datei",
    );
  });
  it("falls back to other for a form the message does not have", () => {
    // Spanish uses "many" for millions; a message without it uses other.
    expect(render("es", files, { count: 1_000_000 })).toBe("1000000 files");
  });
});
