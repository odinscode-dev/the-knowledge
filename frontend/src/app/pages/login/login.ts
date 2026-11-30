import { ChangeDetectionStrategy, Component, inject, signal } from "@angular/core";
import { ActivatedRoute, Router } from "@angular/router";
import { Alert, Button, FormField, Input, PasswordField } from "@odinscode/carbide-ng-core";
import { ApiError } from "../../api/http";
import { Session } from "../../api/session";
import { I18n, TranslatePipe } from "../../i18n/i18n";

/** Where to go after signing in: only a path inside the app, never another site. */
export function safeTarget(target: string | null): string {
  return target?.startsWith("/") && !target.startsWith("//") ? target : "/";
}

@Component({
  selector: "app-login",
  imports: [Alert, Button, FormField, Input, PasswordField, TranslatePipe],
  templateUrl: "./login.html",
  styleUrl: "./login.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class LoginPage {
  private readonly session = inject(Session);
  private readonly router = inject(Router);
  private readonly route = inject(ActivatedRoute);
  private readonly i18n = inject(I18n);

  protected readonly username = signal("");
  protected readonly password = signal("");
  protected readonly busy = signal(false);
  protected readonly error = signal<string | null>(null);

  protected text(event: Event): string {
    return event.target instanceof HTMLInputElement ? event.target.value : "";
  }

  protected async submit(event: Event): Promise<void> {
    event.preventDefault();
    if (this.busy()) return;
    this.busy.set(true);
    this.error.set(null);
    try {
      const auth = await this.session.login(this.username().trim(), this.password());
      this.password.set("");
      const target = safeTarget(this.route.snapshot.queryParamMap.get("next"));
      await this.router.navigateByUrl(auth.must_change_password ? "/password" : target);
    } catch (e) {
      this.password.set("");
      // A wrong login is the one answer worth a short text of its own; anything else
      // (an unreachable server, rate limit) says what it is.
      this.error.set(
        e instanceof ApiError && e.status === 401
          ? this.i18n.t("login.invalid")
          : e instanceof ApiError && e.status === 0
            ? this.i18n.t("login.unreachable")
            : this.i18n.error(e),
      );
    } finally {
      this.busy.set(false);
    }
  }
}
