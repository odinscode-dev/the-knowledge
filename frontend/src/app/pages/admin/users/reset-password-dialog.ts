import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  inject,
  input,
  model,
  output,
  signal,
  untracked,
} from "@angular/core";
import { Alert, Button, Modal, ModalFooter } from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import { AdminApi } from "../api";
import { personName } from "../roles";
import type { AdminUser } from "../schemas";

/**
 * A generic admin reset: confirm, then, once and right here, the new password. There is no email
 * flow, so it is shown like a freshly minted token: copy it now, hand it over directly, it cannot
 * be retrieved again. The person must replace it at their very next sign-in, so the value only
 * has to survive one handover.
 */
@Component({
  selector: "app-reset-password-dialog",
  imports: [Alert, Button, Modal, ModalFooter, TranslatePipe],
  template: `
    <cng-modal
      [open]="open()"
      (openChange)="close($event)"
      [heading]="(password() === null ? 'admin.users.resetTitle' : 'admin.users.resetDoneTitle') | t"
      size="small"
      [dismissible]="!busy()"
      [closeLabel]="'common.cancel' | t"
    >
      @if (password(); as secret) {
        <cng-alert status="critical">
          <strong>{{ "admin.users.copyTitle" | t }}</strong>
          {{ "admin.users.copyBody" | t: { name: name() } }}
        </cng-alert>
        <code class="secret">{{ secret }}</code>
        <button cngButton="secondary" type="button" (click)="copy()">
          {{ (copied() ? "common.copied" : "common.copy") | t }}
        </button>
      } @else {
        <p>{{ "admin.users.resetMessage" | t: { name: name() } }}</p>
        @if (error(); as text) {
          <cng-alert status="negative">{{ text }}</cng-alert>
        }
      }
      <ng-container cngModalFooter>
        @if (password() === null) {
          <button cngButton="ghost" type="button" [disabled]="busy()" (click)="open.set(false)">
            {{ "common.cancel" | t }}
          </button>
          <button cngButton="negative" type="button" [disabled]="busy()" (click)="confirm()">
            {{ "admin.users.reset" | t }}
          </button>
        } @else {
          <button cngButton="primary" type="button" (click)="open.set(false)">{{ "common.done" | t }}</button>
        }
      </ng-container>
    </cng-modal>
  `,
  styles: `
    .secret {
      display: block;
      margin-block: var(--cng-space-4);
      padding: var(--cng-space-3);
      font-family: var(--cng-font-mono);
      overflow-wrap: anywhere;
      user-select: all;
      background: var(--cng-layer-2, var(--cng-layer-1));
      border: 1px solid var(--cng-border-subtle);
      border-radius: var(--cng-radius-control, 2px);
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ResetPasswordDialog {
  readonly open = model(false);
  readonly user = input<AdminUser | null>(null);
  /** The reset happened: the list picks up the fresh "must change password" flag. */
  readonly reset = output<void>();

  private readonly api = inject(AdminApi);
  private readonly i18n = inject(I18n);
  protected readonly password = signal<string | null>(null);
  protected readonly busy = signal(false);
  protected readonly error = signal<string | null>(null);
  protected readonly copied = signal(false);
  protected readonly name = computed(() => {
    const user = this.user();
    return user === null ? "" : personName(user);
  });

  constructor() {
    effect(() => {
      if (!this.open()) return;
      untracked(() => {
        this.password.set(null);
        this.error.set(null);
        this.copied.set(false);
      });
    });
  }

  protected close(open: boolean): void {
    if (!open && !this.busy()) this.open.set(false);
  }

  protected async confirm(): Promise<void> {
    const user = this.user();
    if (user === null) return;
    this.busy.set(true);
    this.error.set(null);
    try {
      const result = await this.api.resetPassword(user.user_id);
      this.password.set(result.password);
      this.reset.emit();
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.busy.set(false);
    }
  }

  protected async copy(): Promise<void> {
    const secret = this.password();
    if (secret === null) return;
    try {
      await navigator.clipboard.writeText(secret);
      this.copied.set(true);
    } catch {
      // The password stays selectable on screen.
    }
  }
}
