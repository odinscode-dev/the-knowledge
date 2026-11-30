import { ChangeDetectionStrategy, Component, input, output } from "@angular/core";
import { Alert, Button, FormField, Input, Textarea } from "@odinscode/carbide-ng-core";
import { TranslatePipe } from "../../i18n/i18n";
import { type EditDraft, newPassage } from "./editDraft";

/**
 * Editing a document in place: its title, then its passages one by one (or its text as a whole,
 * see EditDraft). Saving and cancelling sit in the page's title zone.
 */
@Component({
  selector: "app-edit-tab",
  imports: [Alert, Button, FormField, Input, Textarea, TranslatePipe],
  templateUrl: "./edit-tab.html",
  styleUrl: "./tab.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class EditTab {
  readonly draft = input.required<EditDraft>();
  readonly disabled = input(false);
  /** Why the last save did not go through, shown above the fields. */
  readonly error = input<string | null>(null);
  readonly draftChange = output<EditDraft>();

  protected text(event: Event): string {
    const t = event.target;
    return t instanceof HTMLInputElement || t instanceof HTMLTextAreaElement ? t.value : "";
  }

  protected setTitle(event: Event): void {
    this.draftChange.emit({ ...this.draft(), title: this.text(event) });
  }

  protected setText(event: Event): void {
    const draft = this.draft();
    if (draft.mode === "text") this.draftChange.emit({ ...draft, text: this.text(event) });
  }

  protected setPassage(key: number, event: Event): void {
    const draft = this.draft();
    if (draft.mode !== "passages") return;
    const content = this.text(event);
    this.draftChange.emit({
      ...draft,
      passages: draft.passages.map((p) => (p.key === key ? { ...p, content } : p)),
    });
  }

  protected insertAfter(index: number): void {
    const draft = this.draft();
    if (draft.mode !== "passages") return;
    this.draftChange.emit({
      ...draft,
      passages: [
        ...draft.passages.slice(0, index + 1),
        newPassage(""),
        ...draft.passages.slice(index + 1),
      ],
    });
  }

  protected removePassage(key: number): void {
    const draft = this.draft();
    if (draft.mode !== "passages") return;
    this.draftChange.emit({ ...draft, passages: draft.passages.filter((p) => p.key !== key) });
  }

  protected rows(content: string): number {
    return Math.min(Math.max(content.split("\n").length + 1, 4), 24);
  }
}
