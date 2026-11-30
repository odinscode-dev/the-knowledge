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
  Notifications,
  Textarea,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../i18n/i18n";
import type { MessageKey } from "../../i18n/translate";
import type { DocumentDetail } from "../knowledge/api";
import { DocumentApi, type ValidityChange } from "./api";
import {
  dateChange,
  daysOf,
  endsInPast,
  hasDateChange,
  isDay,
  windowInverted,
} from "./validityDraft";

const STATE_TEXTS: Record<
  "invalidate" | "reinstate",
  { title: MessageKey; message: MessageKey; confirm: MessageKey; done: MessageKey }
> = {
  invalidate: {
    title: "document.validity.invalidate.title",
    message: "document.validity.invalidate.message",
    confirm: "document.validity.invalidate.confirm",
    done: "document.validity.invalidate.done",
  },
  reinstate: {
    title: "document.validity.reinstate.title",
    message: "document.validity.reinstate.message",
    confirm: "document.validity.reinstate.confirm",
    done: "document.validity.reinstate.done",
  },
};

/** Which step the dialog shows: the dates, or the confirmation of invalidating / reinstating. */
type Step = "dates" | "state";

/**
 * A document's validity: move or remove its dates (a renewal is a new end date), and
 * mark it invalid by hand or put it back in force. Marking invalid asks once more, on its own
 * step, because it takes the document out of the search. Every change may carry a reason, which
 * the audit log keeps.
 */
@Component({
  selector: "app-validity-dialog",
  imports: [Alert, Button, FormField, Input, Modal, ModalFooter, Textarea, TranslatePipe],
  templateUrl: "./validity-dialog.html",
  styleUrl: "./validity-dialog.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ValidityDialog {
  readonly open = model(false);
  readonly detail = input.required<DocumentDetail>();
  readonly changed = output<void>();

  private readonly api = inject(DocumentApi);
  protected readonly i18n = inject(I18n);
  private readonly notifications = inject(Notifications);

  protected readonly days = signal({ from: "", until: "" });
  protected readonly reason = signal("");
  protected readonly step = signal<Step>("dates");
  protected readonly busy = signal(false);
  protected readonly error = signal<string | null>(null);

  private readonly initial = computed(() =>
    daysOf(this.detail().valid_from, this.detail().valid_until),
  );

  constructor() {
    // Every opening starts from what is stored now.
    effect(() => {
      if (!this.open()) return;
      untracked(() => {
        this.days.set(this.initial());
        this.reason.set("");
        this.step.set("dates");
        this.error.set(null);
      });
    });
  }

  protected readonly stateText = computed(() => {
    const d = this.detail();
    const date = d.valid_until == null ? null : this.i18n.date(d.valid_until);
    if (!d.valid) return this.i18n.t("document.validity.state.invalid");
    if (d.expired && date !== null) return this.i18n.t("document.validity.state.expired", { date });
    if (date !== null) return this.i18n.t("document.validity.state.validUntil", { date });
    return this.i18n.t("document.validity.state.valid");
  });

  /** Who marked it invalid, when and why: what is on record. */
  protected readonly invalidatedLines = computed(() => {
    const d = this.detail();
    if (d.valid) return [];
    const lines: string[] = [];
    if (d.invalidated_at != null) {
      const date = this.i18n.date(d.invalidated_at);
      const name = d.invalidated_by_name;
      lines.push(
        name == null || name === ""
          ? this.i18n.t("document.validity.invalidatedOnly", { date })
          : this.i18n.t("document.validity.invalidatedOn", { date, name }),
      );
    }
    const why = d.invalidated_reason;
    if (why != null && why !== "") {
      lines.push(this.i18n.t("document.validity.invalidatedReason", { reason: why }));
    }
    return lines;
  });

  protected readonly dateProblem = computed(() => {
    const days = this.days();
    if ((days.from !== "" && !isDay(days.from)) || (days.until !== "" && !isDay(days.until))) {
      return this.i18n.t("document.validity.notADay");
    }
    return windowInverted(days) ? this.i18n.t("document.validity.inverted") : null;
  });
  private readonly change = computed(() => dateChange(this.initial(), this.days()));
  protected readonly canSave = computed(
    () => this.dateProblem() === null && hasDateChange(this.change()),
  );
  protected readonly pastHint = computed(
    () => this.dateProblem() === null && endsInPast(this.days(), new Date()),
  );

  protected readonly invalidating = computed(() => this.detail().valid);
  /** The texts of the second step: the question for marking invalid or for reinstating. */
  protected readonly stateTexts = computed(
    () => STATE_TEXTS[this.invalidating() ? "invalidate" : "reinstate"],
  );

  protected text(event: Event): string {
    const t = event.target;
    return t instanceof HTMLInputElement || t instanceof HTMLTextAreaElement ? t.value : "";
  }

  protected close(open: boolean): void {
    if (!open && !this.busy()) this.open.set(false);
  }

  protected async saveDates(): Promise<void> {
    await this.send(this.change(), this.i18n.t("document.validity.saved"));
  }

  protected async confirmState(): Promise<void> {
    await this.send({ valid: !this.invalidating() }, this.i18n.t(this.stateTexts().done));
  }

  private async send(body: ValidityChange, done: string): Promise<void> {
    const reason = this.reason().trim();
    this.busy.set(true);
    this.error.set(null);
    try {
      await this.api.changeValidity(this.detail().document_id, {
        ...body,
        ...(reason === "" ? {} : { reason }),
      });
      this.notifications.show({ status: "positive", title: done });
      this.changed.emit();
      this.open.set(false);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.busy.set(false);
    }
  }
}
