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
import {
  Alert,
  Button,
  FormField,
  Input,
  Modal,
  ModalFooter,
  Textarea,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import { AdminApi } from "../api";
import type { CuratorFinding } from "../schemas";
import { KIND_LABELS } from "./labels";

/** The backend refuses a longer reason and a mute ending later than a year from now. */
const MAX_REASON = 500;
const MAX_DAYS = 366;
const DEFAULT_DAYS = 90;

function dayString(date: Date): string {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
}

function inDays(days: number): Date {
  const date = new Date();
  date.setDate(date.getDate() + days);
  return date;
}

/** The end of the chosen day in the person's own time zone; null for no day. */
function endOfDay(day: string): Date | null {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(day);
  if (match === null) return null;
  const date = new Date(Number(match[1]), Number(match[2]) - 1, Number(match[3]), 23, 59, 59);
  return Number.isNaN(date.getTime()) ? null : date;
}

/**
 * An admin accepts a finding on purpose: it leaves the list until the chosen day, the
 * reason stays with it, and the audit log keeps both under the document.
 */
@Component({
  selector: "app-mute-dialog",
  imports: [Alert, Button, FormField, Input, Modal, ModalFooter, Textarea, TranslatePipe],
  template: `
    <cng-modal
      [open]="open()"
      (openChange)="close($event)"
      [heading]="'curator.mute.title' | t"
      size="small"
      [dismissible]="!busy()"
      [closeLabel]="'common.cancel' | t"
    >
      <div class="form">
        <p>{{ "curator.mute.message" | t: { kind: kindName(), title: title() } }}</p>
        <cng-form-field [label]="'curator.mute.reason' | t">
          <textarea
            cngTextarea
            rows="3"
            [attr.maxlength]="maxReason"
            [disabled]="busy()"
            [value]="reason()"
            (input)="typedReason($event)"
          ></textarea>
        </cng-form-field>
        <cng-form-field
          [label]="'curator.mute.until' | t"
          [helper]="'curator.mute.untilHint' | t"
          [error]="dateProblem()"
        >
          <input
            cngInput
            type="date"
            [disabled]="busy()"
            [value]="until()"
            (input)="typedUntil($event)"
          />
        </cng-form-field>
        @if (error(); as text) {
          <cng-alert status="negative">{{ text }}</cng-alert>
        }
      </div>
      <ng-container cngModalFooter>
        <button cngButton="ghost" type="button" [disabled]="busy()" (click)="open.set(false)">
          {{ "common.cancel" | t }}
        </button>
        <button cngButton="primary" type="button" [disabled]="!canSave()" (click)="save()">
          {{ "curator.mute.confirm" | t }}
        </button>
      </ng-container>
    </cng-modal>
  `,
  styles: `
    .form {
      display: grid;
      gap: var(--cng-space-4);
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class MuteDialog {
  readonly open = model(false);
  readonly finding = input<CuratorFinding | null>(null);
  /** The document's title, or the words for a document the reader may not see. */
  readonly title = input("");
  readonly muted = output<void>();

  private readonly api = inject(AdminApi);
  private readonly i18n = inject(I18n);
  protected readonly maxReason = MAX_REASON;
  protected readonly reason = signal("");
  protected readonly until = signal(dayString(inDays(DEFAULT_DAYS)));
  protected readonly busy = signal(false);
  protected readonly error = signal<string | null>(null);

  protected readonly kindName = computed(() => {
    const f = this.finding();
    return f === null ? "" : this.i18n.t(KIND_LABELS[f.kind]);
  });
  protected readonly dateProblem = computed(() => {
    const end = endOfDay(this.until());
    return end === null || end <= new Date() || end > inDays(MAX_DAYS)
      ? this.i18n.t("curator.mute.untilInvalid", { days: MAX_DAYS })
      : null;
  });
  protected readonly canSave = computed(
    () => this.reason().trim() !== "" && this.dateProblem() === null && !this.busy(),
  );

  constructor() {
    effect(() => {
      if (!this.open()) return;
      untracked(() => {
        this.reason.set("");
        this.until.set(dayString(inDays(DEFAULT_DAYS)));
        this.error.set(null);
      });
    });
  }

  protected typedReason(event: Event): void {
    if (event.target instanceof HTMLTextAreaElement) this.reason.set(event.target.value);
  }

  protected typedUntil(event: Event): void {
    if (event.target instanceof HTMLInputElement) this.until.set(event.target.value);
  }

  protected close(open: boolean): void {
    if (!open && !this.busy()) this.open.set(false);
  }

  protected async save(): Promise<void> {
    const finding = this.finding();
    const end = endOfDay(this.until());
    if (finding === null || end === null) return;
    this.busy.set(true);
    this.error.set(null);
    try {
      await this.api.muteFinding(finding.kind, finding.document_id, this.reason().trim(), end);
      this.muted.emit();
      this.open.set(false);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.busy.set(false);
    }
  }
}
