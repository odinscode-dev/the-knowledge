import { ChangeDetectionStrategy, Component, computed, input } from "@angular/core";
import { Marked } from "marked";

/**
 * Raw HTML in a document is shown as text, never as markup; the rendered result also passes
 * Angular's sanitizer. A link from an uploaded document leads out of the app, so it opens in a
 * new tab and hands the target page no reference back.
 */
const marked = new Marked({
  gfm: true,
  renderer: {
    html: ({ text }) => escapeHtml(text),
    link({ href, title, tokens }) {
      const label = this.parser.parseInline(tokens);
      const hint = title ? ` title="${escapeHtml(title)}"` : "";
      return `<a href="${escapeHtml(href)}"${hint} target="_blank" rel="noreferrer noopener">${label}</a>`;
    },
  },
});

function escapeHtml(text: string): string {
  return text
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;");
}

/**
 * One passage or a whole text. Only a document whose original was authored as Markdown is
 * interpreted as such: extracted text from a DOCX/PDF/XLSX/PPTX is plain prose, and a contract
 * paragraph that starts with "- " or contains "**wichtig**" must not turn into a list or bold.
 */
@Component({
  selector: "app-passage-body",
  template: `
    @if (isMarkdown()) {
      <div class="markdown" [innerHTML]="html()"></div>
    } @else {
      <p class="plain">{{ content() }}</p>
    }
  `,
  styleUrl: "./passage-body.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class PassageBody {
  readonly content = input.required<string>();
  readonly isMarkdown = input(false);

  protected readonly html = computed(() => marked.parse(this.content(), { async: false }));
}
