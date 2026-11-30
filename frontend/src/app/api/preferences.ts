import { Injectable, signal } from "@angular/core";
import {
  COLOR_SCHEMES,
  DEFAULT_SHELL_PREFERENCES,
  DENSITIES,
  type ShellPreferences,
} from "@odinscode/carbide-ng-shell";
import * as v from "valibot";

const STORAGE_KEY = "ks-shell";

const StoredSchema = v.object({
  colorScheme: v.picklist(COLOR_SCHEMES),
  density: v.picklist(DENSITIES),
  navCollapsed: v.object({
    medium: v.optional(v.boolean()),
    wide: v.optional(v.boolean()),
  }),
  openGroups: v.array(v.string()),
});

function read(): ShellPreferences {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (raw === null) return DEFAULT_SHELL_PREFERENCES;
    const parsed = v.safeParse(StoredSchema, JSON.parse(raw));
    if (!parsed.success) return DEFAULT_SHELL_PREFERENCES;
    const { medium, wide } = parsed.output.navCollapsed;
    return {
      ...parsed.output,
      navCollapsed: {
        ...(medium === undefined ? {} : { medium }),
        ...(wide === undefined ? {} : { wide }),
      },
    };
  } catch {
    return DEFAULT_SHELL_PREFERENCES;
  }
}

/**
 * Colour scheme, density and menu state of the shell. The backend has no place for display
 * preferences of an account, so they stay in this browser; blocked storage only means they
 * do not survive a reload.
 */
@Injectable({ providedIn: "root" })
export class ShellSettings {
  private readonly current = signal<ShellPreferences>(read());

  readonly value = this.current.asReadonly();

  change(next: ShellPreferences): void {
    this.current.set(next);
    try {
      localStorage.setItem(STORAGE_KEY, JSON.stringify(next));
    } catch {
      // Best effort.
    }
  }
}
