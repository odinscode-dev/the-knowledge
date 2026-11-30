import { ChangeDetectionStrategy, Component, computed, inject, signal } from "@angular/core";
import { Router } from "@angular/router";
import { Alert, Button, FormField, Input, PasswordField } from "@odinscode/carbide-ng-core";
import { Session } from "../../api/session";
import { I18n, TranslatePipe } from "../../i18n/i18n";

const MIN_LENGTH = 8;

/**
 * Takeover shown instead of the app while an admin's reset password is still the one in use.
 * There is no way past it except choosing a password or signing out; the backend gates the
 * same boundary independently (requireAuth in internal/httpapi/auth.go).
 */
@Component({
  selector: "app-password",
  imports: [Alert, Button, FormField, Input, PasswordField, TranslatePipe],
  templateUrl: "./password.html",
  styleUrl: "../login/login.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class PasswordPage {
  private readonly session = inject(Session);
  private readonly router = inject(Router);
  private readonly i18n = inject(I18n);

  protected readonly current = signal("");
  protected readonly next = signal("");
  protected readonly repeat = signal("");
  protected readonly busy = signal(false);
  protected readonly error = signal<string | null>(null);
  protected readonly mismatch = computed(() =>
    this.repeat() !== "" && this.next() !== this.repeat()
      ? this.i18n.t("changePassword.mismatch")
      : null,
  );
  protected readonly valid = computed(
    () =>
      this.current() !== "" && this.next().length >= MIN_LENGTH && this.next() === this.repeat(),
  );

  protected text(event: Event): string {
    return event.target instanceof HTMLInputElement ? event.target.value : "";
  }

  protected async submit(event: Event): Promise<void> {
    event.preventDefault();
    if (this.busy() || !this.valid()) return;
    this.busy.set(true);
    this.error.set(null);
    try {
      await this.session.changePassword(this.current(), this.next());
      await this.router.navigateByUrl("/");
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.busy.set(false);
    }
  }

  protected logout(): void {
    void this.session.logout();
  }
}
