import { ChangeDetectionStrategy, Component, inject, input } from "@angular/core";
import { I18n, TranslatePipe } from "../../i18n/i18n";
import { pagesLabel } from "../../shared/pages";
import { PassageBody } from "../../shared/passage-body";
import type { DocumentDetail } from "../knowledge/api";

/** Whether a document's text is Markdown source: only when it was authored as such. */
export function isMarkdownDocument(detail: DocumentDetail): boolean {
  return detail.storage_content_type === "text/markdown" || detail.content_type === "text/markdown";
}

/**
 * The document's text as it was stored. A document from before raw texts were kept has only its
 * passages; they are shown one after another, and it says so.
 */
@Component({
  selector: "app-text-tab",
  imports: [PassageBody, TranslatePipe],
  template: `
    <div class="reading">
      @if (detail().text !== null) {
        <app-passage-body [content]="detail().text ?? ''" [isMarkdown]="markdown()" />
      } @else {
        <p class="note">{{ "document.text.fromPassages" | t }}</p>
        @for (chunk of detail().chunks; track chunk.chunk_index) {
          <app-passage-body [content]="chunk.content" [isMarkdown]="markdown()" />
        }
      }
    </div>
  `,
  styles: `
    .reading {
      max-inline-size: 60rem;
    }
    .note {
      color: var(--cng-text-secondary);
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TextTab {
  readonly detail = input.required<DocumentDetail>();
  protected markdown(): boolean {
    return isMarkdownDocument(this.detail());
  }
}

/** The passages the search finds the document by, in order. */
@Component({
  selector: "app-passages-tab",
  imports: [PassageBody, TranslatePipe],
  template: `
    <div class="passages">
      @for (chunk of detail().chunks; track chunk.chunk_index) {
        <article>
          <h3>
            {{ "document.edit.passage" | t: { number: chunk.chunk_index + 1 } }}
            @if (pages(chunk.page_from, chunk.page_to); as p) {
              · {{ p }}
            }
          </h3>
          <app-passage-body [content]="chunk.content" [isMarkdown]="markdown()" />
        </article>
      }
    </div>
  `,
  styles: `
    .passages {
      display: grid;
      gap: var(--cng-space-4);
      max-inline-size: 60rem;
    }
    article {
      padding: var(--cng-space-4);
      background: var(--cng-layer-1);
      border: 1px solid var(--cng-border-subtle);
      border-radius: var(--cng-radius-surface);
    }
    h3 {
      margin: 0 0 var(--cng-space-3);
      font-size: var(--cng-fs-small);
      color: var(--cng-text-secondary);
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class PassagesTab {
  readonly detail = input.required<DocumentDetail>();
  private readonly i18n = inject(I18n);
  protected pages(from?: number, to?: number): string {
    return pagesLabel(this.i18n, from, to);
  }
  protected markdown(): boolean {
    return isMarkdownDocument(this.detail());
  }
}
