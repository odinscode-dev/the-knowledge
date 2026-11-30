import {
  ChangeDetectionStrategy,
  Component,
  inject,
  input,
  model,
  output,
  signal,
} from "@angular/core";
import { Alert, Button, FormField, Modal, ModalFooter, Textarea } from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../i18n/i18n";
import { DocumentApi } from "./api";

/**
 * Rejecting a document that awaits approval: the reason is required, it is what whoever
 * revises the document reads. Nobody is addressed; the document is marked, and its creator or an
 * admin/supervisor revises it.
 */
@Component({
  selector: "app-reject-dialog",
  imports: [Alert, Button, FormField, Modal, ModalFooter, Textarea, TranslatePipe],
  template: `
    <cng-modal
      [open]="open()"
      (openChange)="close($event)"
      [heading]="'knowledge.reject.title' | t"
      size="small"
      [dismissible]="!busy()"
      [closeLabel]="'common.cancel' | t"
    >
      <p>{{ "knowledge.reject.message" | t: { title: title() } }}</p>
      <cng-form-field
        [label]="'knowledge.reject.reason' | t"
        [helper]="'knowledge.reject.reasonHint' | t"
        required
      >
        <textarea
          cngTextarea
          rows="4"
          required
          [disabled]="busy()"
          [value]="reason()"
          (input)="typed($event)"
        ></textarea>
      </cng-form-field>
      @if (error(); as text) {
        <cng-alert status="negative">{{ text }}</cng-alert>
      }
      <ng-container cngModalFooter>
        <button cngButton="ghost" type="button" [disabled]="busy()" (click)="open.set(false)">
          {{ "common.cancel" | t }}
        </button>
        <button
          cngButton="negative"
          type="button"
          [disabled]="busy() || reason().trim() === ''"
          (click)="send()"
        >
          {{ "knowledge.reject.confirm" | t }}
        </button>
      </ng-container>
    </cng-modal>
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class RejectDialog {
  readonly open = model(false);
  readonly documentId = input.required<string>();
  readonly title = input.required<string>();
  /** The document was rejected with this reason. */
  readonly rejected = output<string>();

  private readonly api = inject(DocumentApi);
  private readonly i18n = inject(I18n);
  protected readonly reason = signal("");
  protected readonly busy = signal(false);
  protected readonly error = signal<string | null>(null);

  protected typed(event: Event): void {
    if (event.target instanceof HTMLTextAreaElement) this.reason.set(event.target.value);
  }

  protected close(open: boolean): void {
    if (!open && !this.busy()) this.open.set(false);
  }

  protected async send(): Promise<void> {
    const reason = this.reason().trim();
    this.busy.set(true);
    this.error.set(null);
    try {
      await this.api.reject(this.documentId(), reason);
      this.rejected.emit(reason);
      this.reason.set("");
      this.open.set(false);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.busy.set(false);
    }
  }
}
