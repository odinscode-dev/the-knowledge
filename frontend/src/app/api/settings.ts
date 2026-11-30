import { Injectable, inject, signal } from "@angular/core";
import * as v from "valibot";
import { DEFAULT_LANGUAGE, LANGUAGES } from "../i18n/languages";
import { pickOneOf } from "../lib/guards";
import { Api } from "./http";

/** Installation-wide settings. `company_name` is "" when unset. */
const AppSettingsSchema = v.object({
  approval_required: v.boolean(),
  company_name: v.string(),
  trash_retention_days: v.number(),
  // When the daily backup runs (HH:MM and an IANA time zone); "" = what the .env says.
  backup_at: v.string(),
  backup_timezone: v.string(),
  // Whether the curator checks the corpus and shows its findings, and every how many hours.
  curator_enabled: v.boolean(),
  curator_interval_hours: v.number(),
  // A language this interface does not offer reads as the default one.
  default_language: v.pipe(
    v.string(),
    v.transform((language) => pickOneOf(LANGUAGES, language) ?? DEFAULT_LANGUAGE),
  ),
});

export type AppSettings = v.InferOutput<typeof AppSettingsSchema>;

/** The settings of the installation (`/api/v1/settings`), read once and kept current. */
@Injectable({ providedIn: "root" })
export class Settings {
  private readonly api = inject(Api);
  private readonly loaded = signal<AppSettings | null>(null);

  readonly value = this.loaded.asReadonly();

  async load(): Promise<AppSettings> {
    const settings = await this.api.get(
      "/api/v1/settings",
      AppSettingsSchema,
      "could not load settings",
    );
    this.loaded.set(settings);
    return settings;
  }

  /** Admin only. Each call sends only the field it changed; the backend leaves the rest alone. */
  async patch(change: Partial<AppSettings>): Promise<AppSettings> {
    const settings = await this.api.patch(
      "/api/v1/settings",
      change,
      AppSettingsSchema,
      "could not save settings",
    );
    this.loaded.set(settings);
    return settings;
  }
}
