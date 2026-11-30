import {
  booleanAttribute,
  ChangeDetectionStrategy,
  Component,
  inject,
  input,
  model,
  signal,
} from "@angular/core";
import { Alert, Button, Modal, ModalFooter } from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../i18n/i18n";

/**
 * A question with one irreversible-looking answer: delete, purge, restore. `action` does the
 * work; while it runs the dialog stays, and a failure is said inside it, in the person's
 * language. It closes itself once the action succeeded.
 */
@Component({
  selector: "app-confirm-dialog",
  imports: [Alert, Button, Modal, ModalFooter, TranslatePipe],
  template: `
    <cng-modal
      [open]="open()"
      (openChange)="close($event)"
      [heading]="heading()"
      size="small"
      [dismissible]="!busy()"
      [closeLabel]="'common.cancel' | t"
    >
      <p>{{ message() }}</p>
      @if (error(); as text) {
        <cng-alert status="negative">{{ text }}</cng-alert>
      }
      <ng-container cngModalFooter>
        <button cngButton="ghost" type="button" [disabled]="busy()" (click)="open.set(false)">
          {{ "common.cancel" | t }}
        </button>
        <button
          [cngButton]="danger() ? 'negative' : 'primary'"
          type="button"
          [disabled]="busy()"
          (click)="confirm()"
        >
          {{ confirmText() }}
        </button>
      </ng-container>
    </cng-modal>
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ConfirmDialog {
  readonly open = model(false);
  readonly heading = input.required<string>();
  readonly message = input.required<string>();
  readonly confirmText = input.required<string>();
  readonly danger = input(false, { transform: booleanAttribute });
  readonly action = input.required<() => Promise<void>>();

  private readonly i18n = inject(I18n);
  protected readonly busy = signal(false);
  protected readonly error = signal<string | null>(null);

  protected close(open: boolean): void {
    if (open) return;
    if (!this.busy()) this.open.set(false);
  }

  protected async confirm(): Promise<void> {
    this.busy.set(true);
    this.error.set(null);
    try {
      await this.action()();
      this.open.set(false);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.busy.set(false);
    }
  }
}
