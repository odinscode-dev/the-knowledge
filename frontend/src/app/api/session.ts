import { computed, Injectable, inject, signal } from "@angular/core";
import { Router } from "@angular/router";
import * as v from "valibot";
import { I18n } from "../i18n/i18n";
import { isLanguage, type Language } from "../i18n/languages";
import { maybe } from "../lib/schemas";
import { Api, ApiError } from "./http";
import { Settings } from "./settings";

/** The role of an account decides what it may do; the backend enforces it independently. */
export const ROLES = ["admin", "supervisor", "user1", "user2"] as const;
export type Role = (typeof ROLES)[number];

/** GET /api/v1/me: who the signed-in person is. */
const ProfileSchema = v.object({
  user_id: v.string(),
  role: v.string(),
  display_name: v.string(),
  first_name: v.string(),
  last_name: v.string(),
  // Absent or null follows the installation default.
  language: maybe(v.string()),
});

export type Profile = v.InferOutput<typeof ProfileSchema>;

/** GET /api/auth/me: the session itself. */
const AuthSchema = v.object({
  username: v.string(),
  must_change_password: v.optional(v.boolean(), false),
});

type Auth = v.InferOutput<typeof AuthSchema>;

/**
 * Who is signed in. The cookie is the server's; this only knows the answers of
 * `/api/auth/me` and `/api/v1/me` and reacts when any call says the session is gone.
 */
@Injectable({ providedIn: "root" })
export class Session {
  private readonly api = inject(Api);
  private readonly router = inject(Router);
  private readonly i18n = inject(I18n);
  private readonly settings = inject(Settings);
  private readonly auth = signal<Auth | null>(null);
  private readonly person = signal<Profile | null>(null);
  private known: Promise<Auth | null> | null = null;

  readonly profile = this.person.asReadonly();
  readonly username = computed(() => this.auth()?.username ?? "");
  readonly mustChangePassword = computed(() => this.auth()?.must_change_password ?? false);

  /** The role, or the plainest one until the profile is known. */
  readonly role = computed<Role>(() => {
    const role = this.person()?.role;
    return ROLES.find((r) => r === role) ?? "user2";
  });
  readonly isAdmin = computed(() => this.role() === "admin");
  readonly canApprove = computed(() => this.role() === "admin" || this.role() === "supervisor");
  readonly canManageGroups = this.canApprove;
  readonly canManageDepartments = computed(() => this.role() !== "user2");

  /** The name shown for the person: "Last, First", else the display name, else the login. */
  readonly name = computed(() => {
    const p = this.person();
    if (p === null) return this.username();
    if (p.first_name !== "" || p.last_name !== "") {
      return [p.last_name, p.first_name].filter((part) => part !== "").join(", ");
    }
    return p.display_name || this.username();
  });

  constructor() {
    this.api.onSessionLost(() => {
      this.forget();
      void this.router.navigateByUrl("/login");
    });
  }

  /** The session, asking the server once; "not signed in" is an answer too. */
  ensure(): Promise<Auth | null> {
    this.known ??= this.api
      .get("/api/auth/me", AuthSchema, "could not load the session")
      .then((auth) => this.enter(auth))
      .catch((e: unknown) => {
        if (e instanceof ApiError && e.status === 401) return null;
        // Only a failed question is asked again.
        this.known = null;
        throw e;
      });
    return this.known;
  }

  async login(username: string, password: string): Promise<Auth> {
    await this.api.post(
      "/api/auth/login",
      { username, password },
      v.object({ username: v.string() }),
      "could not sign in",
    );
    this.known = null;
    const auth = await this.ensure();
    if (auth === null) throw new ApiError(401, "login_invalid", "login failed");
    return auth;
  }

  async changePassword(currentPassword: string, newPassword: string): Promise<void> {
    await this.api.send(
      "POST",
      "/api/auth/change-password",
      { current_password: currentPassword, new_password: newPassword },
      "could not change the password",
    );
    this.known = null;
    await this.ensure();
  }

  async logout(): Promise<void> {
    try {
      await this.api.send("POST", "/api/auth/logout");
    } finally {
      this.forget();
      await this.router.navigateByUrl("/login");
    }
  }

  /** Saves the person's own interface language; `null` goes back to the installation's. */
  async setLanguage(language: Language | null): Promise<void> {
    await this.api.send(
      "PATCH",
      "/api/v1/me",
      { language: language ?? "" },
      "could not save the language",
    );
    this.person.update((p) => (p === null ? p : { ...p, language }));
    await this.applyLanguage();
  }

  private async enter(auth: Auth): Promise<Auth> {
    this.auth.set(auth);
    // The forced password change comes before anything else; the backend gates the rest.
    if (auth.must_change_password) return auth;
    const [profile] = await Promise.all([
      this.api.get("/api/v1/me", ProfileSchema, "could not load the profile"),
      this.settings.load().catch(() => null),
    ]);
    this.person.set(profile);
    await this.applyLanguage();
    return auth;
  }

  private async applyLanguage(): Promise<void> {
    const own = this.person()?.language;
    const fallback = this.settings.value()?.default_language;
    const chosen = isLanguage(own) ? own : fallback;
    if (chosen !== undefined) await this.i18n.use(chosen);
  }

  private forget(): void {
    this.auth.set(null);
    this.person.set(null);
    this.known = null;
  }
}
