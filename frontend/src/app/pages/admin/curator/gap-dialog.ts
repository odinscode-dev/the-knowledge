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
  Select,
  Textarea,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import { isOneOf } from "../../../lib/guards";
import { AdminApi } from "../api";
import { CURATOR_GAP_OUTCOMES, type CuratorGap, type CuratorGapOutcome } from "../schemas";
import { OUTCOME_HINTS, OUTCOME_LABELS } from "./labels";

/** The backend refuses a longer reason or reference. */
const MAX_REASON = 500;
const MAX_REFERENCE = 300;

/**
 * An admin decides what a group of searches means: the knowledge is missing (with the
 * ticket or task that writes it), a document exists but is not found, or the question does not
 * belong in TK. A decision on a group already decided replaces the earlier one.
 */
@Component({
  selector: "app-gap-dialog",
  imports: [Alert, Button, FormField, Input, Modal, ModalFooter, Select, Textarea, TranslatePipe],
  template: `
    <cng-modal
      [open]="open()"
      (openChange)="close($event)"
      [heading]="'curator.gaps.decide.title' | t"
      size="small"
      [dismissible]="!busy()"
      [closeLabel]="'common.cancel' | t"
    >
      <div class="form">
        <p>{{ "curator.gaps.decide.message" | t: { term: gap()?.term ?? "", count: gap()?.searches ?? 0 } }}</p>
        <cng-form-field [label]="'curator.gaps.decide.outcome' | t" [helper]="hint()">
          <select cngSelect [disabled]="busy()" (change)="pickOutcome($event)">
            @for (o of outcomes; track o) {
              <option [value]="o" [selected]="outcome() === o">{{ label(o) }}</option>
            }
          </select>
        </cng-form-field>
        <cng-form-field [label]="'curator.gaps.decide.reason' | t">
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
          [label]="(needsReference() ? 'curator.gaps.decide.reference' : 'curator.gaps.decide.referenceOptional') | t"
          [helper]="'curator.gaps.decide.referenceHint' | t"
        >
          <input
            cngInput
            [attr.maxlength]="maxReference"
            [disabled]="busy()"
            [value]="reference()"
            (input)="typedReference($event)"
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
          {{ "curator.gaps.decide.confirm" | t }}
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
export class GapDialog {
  readonly open = model(false);
  readonly gap = input<CuratorGap | null>(null);
  readonly decided = output<void>();

  private readonly api = inject(AdminApi);
  private readonly i18n = inject(I18n);
  protected readonly outcomes = CURATOR_GAP_OUTCOMES;
  protected readonly maxReason = MAX_REASON;
  protected readonly maxReference = MAX_REFERENCE;
  protected readonly outcome = signal<CuratorGapOutcome>("gap");
  protected readonly reason = signal("");
  protected readonly reference = signal("");
  protected readonly busy = signal(false);
  protected readonly error = signal<string | null>(null);

  protected readonly needsReference = computed(() => this.outcome() === "gap");
  protected readonly canSave = computed(
    () =>
      this.reason().trim() !== "" &&
      (!this.needsReference() || this.reference().trim() !== "") &&
      !this.busy(),
  );
  protected readonly hint = computed(() => this.i18n.t(OUTCOME_HINTS[this.outcome()]));

  constructor() {
    effect(() => {
      const gap = this.gap();
      if (!this.open() || gap === null) return;
      untracked(() => {
        this.outcome.set(gap.decision?.outcome ?? "gap");
        this.reason.set(gap.decision?.reason ?? "");
        this.reference.set(gap.decision?.reference ?? "");
        this.error.set(null);
      });
    });
  }

  protected label(outcome: CuratorGapOutcome): string {
    return this.i18n.t(OUTCOME_LABELS[outcome]);
  }

  protected pickOutcome(event: Event): void {
    if (
      event.target instanceof HTMLSelectElement &&
      isOneOf(CURATOR_GAP_OUTCOMES, event.target.value)
    ) {
      this.outcome.set(event.target.value);
    }
  }

  protected typedReason(event: Event): void {
    if (event.target instanceof HTMLTextAreaElement) this.reason.set(event.target.value);
  }

  protected typedReference(event: Event): void {
    if (event.target instanceof HTMLInputElement) this.reference.set(event.target.value);
  }

  protected close(open: boolean): void {
    if (!open && !this.busy()) this.open.set(false);
  }

  protected async save(): Promise<void> {
    const gap = this.gap();
    if (gap === null) return;
    this.busy.set(true);
    this.error.set(null);
    try {
      await this.api.decideGap(
        gap.key,
        this.outcome(),
        this.reason().trim(),
        this.reference().trim(),
      );
      this.decided.emit();
      this.open.set(false);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.busy.set(false);
    }
  }
}
