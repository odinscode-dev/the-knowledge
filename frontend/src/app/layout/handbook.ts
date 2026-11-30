import {
  ChangeDetectionStrategy,
  Component,
  effect,
  inject,
  model,
  signal,
  untracked,
} from "@angular/core";
import { Reader, type ReaderSection } from "@odinscode/carbide-ng-core";
import { Marked } from "marked";
import { HandbookApi } from "../api/handbook";
import { I18n, TranslatePipe } from "../i18n/i18n";

/** Raw HTML in the handbook is shown as text; pictures load from the handbook's own path. */
function renderer(lang: string): Marked {
  const escapeHtml = (t: string) =>
    t
      .replaceAll("&", "&amp;")
      .replaceAll("<", "&lt;")
      .replaceAll(">", "&gt;")
      .replaceAll('"', "&quot;");
  return new Marked({
    gfm: true,
    renderer: {
      html: ({ text }) => escapeHtml(text),
      image({ href, text }) {
        const name = href.startsWith("images/") ? href.slice("images/".length) : "";
        if (!/^[a-z0-9-]+\.svg$/.test(name)) return escapeHtml(text);
        const src = `/api/v1/handbook/images/${name}?lang=${encodeURIComponent(lang)}`;
        return `<figure><img src="${src}" alt="${escapeHtml(text)}" loading="lazy"><figcaption>${escapeHtml(text)}</figcaption></figure>`;
      },
      link({ href, title, tokens }) {
        const label = this.parser.parseInline(tokens);
        const hint = title ? ` title="${escapeHtml(title)}"` : "";
        return `<a href="${escapeHtml(href)}"${hint} target="_blank" rel="noreferrer noopener">${label}</a>`;
      },
    },
  });
}

/** The handbook over the application: contents, search, every function explained. */
@Component({
  selector: "app-handbook",
  imports: [Reader, TranslatePipe],
  template: `
    <cng-reader
      [(open)]="open"
      [(current)]="current"
      [heading]="'handbook.title' | t"
      [sections]="sections()"
      [closeLabel]="'menu.close' | t"
      [contentsLabel]="'handbook.contents' | t"
      [searchLabel]="'handbook.search' | t"
      [searchPlaceholder]="'handbook.searchPlaceholder' | t"
      [clearLabel]="'handbook.clear' | t"
      [noResultsText]="'handbook.nothing' | t"
      [resultsText]="resultsText"
    />
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class HandbookOverlay {
  readonly open = model(false);
  readonly current = model<string | null>(null);

  private readonly api = inject(HandbookApi);
  private readonly i18n = inject(I18n);
  protected readonly sections = signal<readonly ReaderSection[]>([]);
  private loaded = "";
  protected readonly resultsText = (count: number): string =>
    this.i18n.t("handbook.results", { count });

  constructor() {
    effect(() => {
      const lang = this.i18n.language();
      if (!this.open() || this.loaded === lang) return;
      untracked(() => void this.load(lang));
    });
  }

  private async load(lang: string): Promise<void> {
    try {
      const book = await this.api.get(lang);
      const md = renderer(book.lang);
      this.sections.set(
        book.sections.map((s) => ({
          id: s.id,
          title: s.title,
          level: s.level,
          html: md.parse(s.markdown, { async: false }),
        })),
      );
      this.loaded = lang;
    } catch (e) {
      this.sections.set([
        { id: "error", title: this.i18n.t("handbook.title"), html: `<p>${this.i18n.error(e)}</p>` },
      ]);
    }
  }
}
