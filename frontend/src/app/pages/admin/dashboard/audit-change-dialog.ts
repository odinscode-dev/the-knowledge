import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  inject,
  input,
  model,
  signal,
  untracked,
} from "@angular/core";
import { Alert, Button, Modal, ModalFooter } from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import { isMessageKey } from "../../../i18n/translate";
import { AdminApi } from "../api";
import { countChanges, diffLines, withContext } from "../lineDiff";
import type { AuditChange, AuditEvent } from "../schemas";

const MARK = { same: " ", add: "+", del: "−" } as const;

/**
 * What one audited write did to its document: the title before and after, and the text as a line
 * diff (or, for a creation, the text as it was created).
 */
@Component({
  selector: "app-audit-change-dialog",
  imports: [Alert, Button, Modal, ModalFooter, TranslatePipe],
  templateUrl: "./audit-change-dialog.html",
  styleUrl: "./audit-change-dialog.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AuditChangeDialog {
  readonly open = model(false);
  readonly event = input<AuditEvent | null>(null);
  /** The audit row in words ("Document edited") and who did it, as the table shows them. */
  readonly what = input("");
  readonly who = input("");

  private readonly api = inject(AdminApi);
  protected readonly i18n = inject(I18n);
  protected readonly result = signal<AuditChange | null>(null);
  protected readonly error = signal<string | null>(null);
  protected readonly mark = MARK;

  protected readonly meta = computed(() => {
    const e = this.event();
    return e === null
      ? ""
      : [this.what(), this.who(), this.i18n.dateTime(e.occurred_at)].join(" · ");
  });

  protected readonly unavailableText = computed(() => {
    const key = `admin.audit.change.unavailable.${this.result()?.reason}`;
    return isMessageKey(key)
      ? this.i18n.t(key)
      : this.i18n.t("admin.audit.change.unavailable.unsupported");
  });

  /** The part of the answer this dialog can draw, with everything derived once. */
  protected readonly change = computed(() => {
    const result = this.result();
    if (result?.available !== true || result.change === undefined) return null;
    const { before, after, after_is_current } = result.change;
    const created = before === null;
    const textBefore = before?.text ?? "";
    const diff = created ? [] : diffLines(textBefore, after.text);
    const { added, removed } = countChanges(diff);
    return {
      action: result.action,
      created,
      titleBefore: before?.title ?? "",
      titleChanged: before !== null && before.title !== after.title,
      titleAfter: after.title,
      approximate: (before?.text_is_approximate ?? false) || after.text_is_approximate,
      noText: textBefore === "" && after.text === "",
      textAfter: after.text,
      afterIsCurrent: after_is_current,
      same: added === 0 && removed === 0,
      added,
      removed,
      items: withContext(diff),
    };
  });

  constructor() {
    effect(() => {
      const event = this.event();
      if (!this.open() || event === null) return;
      untracked(() => {
        this.result.set(null);
        this.error.set(null);
        void this.load(event.id);
      });
    });
  }

  private async load(id: string): Promise<void> {
    try {
      this.result.set(await this.api.auditChange(id));
    } catch (e) {
      this.error.set(this.i18n.error(e));
    }
  }
}
