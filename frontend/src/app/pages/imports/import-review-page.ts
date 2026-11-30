import {
  ChangeDetectionStrategy,
  Component,
  computed,
  DestroyRef,
  effect,
  inject,
  input,
  signal,
  untracked,
} from "@angular/core";
import { Router, RouterLink } from "@angular/router";
import {
  Alert,
  Badge,
  Button,
  Checkbox,
  Choice,
  FormField,
  Input,
  Notifications,
  Page,
  Textarea,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../i18n/i18n";
import { type Department, KnowledgeApi } from "../knowledge/api";
import { type ImportDetail, type ImportPage, ImportsApi } from "./api";
import { STATE_LABEL, sourceLabel } from "./imports-page";

/**
 * One import: the page's picture next to its recognized text, to correct what the recognition
 * got wrong, set printed page numbers and leave out pages; then store it as a document.
 */
@Component({
  selector: "app-import-review-page",
  imports: [
    Alert,
    Badge,
    Button,
    Checkbox,
    Choice,
    FormField,
    Input,
    Page,
    RouterLink,
    Textarea,
    TranslatePipe,
  ],
  template: `
    <cng-page fill [heading]="heading()">
      <p class="back"><a routerLink="/imports">{{ "imports.review.back" | t }}</a></p>
      @if (error(); as text) {
        <cng-alert status="negative">{{ text }}</cng-alert>
      }
      @if (detail(); as d) {
        <p class="note">
          {{ stateText(d) }}
          @if (d.low_confidence > 0) {
            · {{ "imports.review.uncertainCount" | t: { count: d.low_confidence } }}
          }
        </p>
        @if (d.status === "failed") {
          <cng-alert status="negative">{{ d.error }}</cng-alert>
        }
        @if (d.status === "done" && d.document_id) {
          <p><a [routerLink]="['/documents', d.document_id]">{{ "imports.review.openDocument" | t }}</a></p>
        }
        @if (d.status === "ready") {
          <p class="hint">{{ "imports.review.agentHint" | t }}</p>
        }
        @if (d.pages.length > 0) {
          <div class="layout">
            <nav class="pages" [attr.aria-label]="'imports.column.pages' | t">
              @for (p of d.pages; track p.position) {
                <button
                  type="button"
                  class="page-btn"
                  [class.active]="p.position === current()"
                  [class.low]="p.low_confidence"
                  [class.skip]="p.skip"
                  (click)="select(p.position)"
                >
                  {{ "imports.review.page" | t: { n: p.position } }}
                  @if (p.printed_page) {
                    <span class="sub">({{ p.printed_page }})</span>
                  }
                </button>
              }
            </nav>
            @if (page(); as p) {
              <div class="picture">
                @if (imageUrl(); as url) {
                  <img [src]="url" [alt]="'imports.review.page' | t: { n: p.position }" />
                } @else {
                  <p class="note">{{ "imports.review.noImage" | t }}</p>
                }
              </div>
              <div class="editor">
                <div class="flags">
                  @if (p.from_pdf) {
                    <cng-badge status="info">{{ "imports.review.fromPdf" | t }}</cng-badge>
                  } @else if (p.confidence !== null && p.confidence !== undefined) {
                    <cng-badge [status]="p.low_confidence ? 'critical' : 'neutral'">
                      {{ "imports.review.confidence" | t: { value: round(p.confidence) } }}
                    </cng-badge>
                  }
                  @if (p.low_confidence) {
                    <cng-badge status="critical">{{ "imports.review.uncertain" | t }}</cng-badge>
                  }
                  @if (p.check_formulas) {
                    <cng-badge status="info">{{ "imports.review.formulas" | t }}</cng-badge>
                  }
                  @if (p.corrected) {
                    <cng-badge status="positive">{{ "imports.review.corrected" | t }}</cng-badge>
                  }
                </div>
                <textarea
                  cngTextarea
                  class="text"
                  [attr.aria-label]="'imports.review.page' | t: { n: p.position }"
                  [disabled]="!editable() || busy()"
                  [value]="text()"
                  (input)="text.set(area($event))"
                ></textarea>
                <div class="row">
                  <cng-form-field [label]="'imports.review.printed' | t">
                    <input cngInput type="number" min="0" [disabled]="!editable() || busy()" [value]="printed()" (input)="printed.set(num($event))" />
                  </cng-form-field>
                  <label cngChoice>
                    <input type="checkbox" cngCheckbox [disabled]="!editable() || busy()" [checked]="skip()" (change)="skip.set(checked($event))" />
                    {{ "imports.review.skip" | t }}
                  </label>
                  <button cngButton="primary" type="button" [disabled]="!editable() || busy() || !dirty()" (click)="savePage()">
                    {{ "imports.review.save" | t }}
                  </button>
                </div>
              </div>
            }
          </div>
        }
        @if (d.status === "ready") {
          <section class="store">
            <cng-form-field [label]="'imports.review.storeTitle' | t">
              <input cngInput [disabled]="busy()" [value]="docTitle()" (input)="docTitle.set(val($event))" />
            </cng-form-field>
            <fieldset class="depts">
              <legend>{{ "imports.upload.departments" | t }}</legend>
              @for (dep of departments(); track dep.id) {
                <label cngChoice>
                  <input type="checkbox" cngCheckbox [disabled]="busy()" [checked]="chosen().includes(dep.name)" (change)="toggle(dep.name, checked($event))" />
                  {{ dep.name }}
                </label>
              }
            </fieldset>
            <button cngButton="primary" type="button" [disabled]="busy() || dirty() || chosen().length === 0" (click)="store()">
              {{ "imports.review.store" | t }}
            </button>
          </section>
        }
        <section class="danger">
          <button cngButton="negative" type="button" [disabled]="busy()" (click)="remove()">
            {{ "imports.review.delete" | t }}
          </button>
        </section>
      }
    </cng-page>
  `,
  styles: `
    :host {
      display: contents;
    }
    .note,
    .hint {
      margin: 0;
      color: var(--cng-text-secondary);
    }
    .hint {
      font-size: var(--cng-fs-small);
    }
    .back {
      margin: 0;
    }
    .layout {
      display: grid;
      grid-template-columns: 9rem minmax(0, 1fr) minmax(0, 1fr);
      gap: var(--cng-space-4);
      min-block-size: 0;
      flex: 1;
    }
    .pages {
      display: grid;
      align-content: start;
      gap: var(--cng-space-1);
      overflow-y: auto;
      max-block-size: 70vh;
    }
    .page-btn {
      padding: var(--cng-space-1) var(--cng-space-2);
      text-align: start;
      font: inherit;
      color: var(--cng-text);
      background: var(--cng-layer-1);
      border: 1px solid var(--cng-border-subtle);
      border-radius: var(--cng-radius-control, var(--cng-radius-surface));
      cursor: pointer;
    }
    .page-btn.active {
      border-color: var(--cng-accent);
      outline: 1px solid var(--cng-accent);
    }
    .page-btn.low {
      border-inline-start: 4px solid var(--cng-status-critical-fg);
    }
    .page-btn.skip {
      text-decoration: line-through;
      color: var(--cng-text-secondary);
    }
    .sub {
      color: var(--cng-text-secondary);
    }
    .picture {
      overflow: auto;
      max-block-size: 70vh;
      background: var(--cng-layer-1);
      border-radius: var(--cng-radius-surface);
    }
    .picture img {
      display: block;
      inline-size: 100%;
      block-size: auto;
    }
    .editor {
      display: grid;
      grid-template-rows: auto 1fr auto;
      gap: var(--cng-space-3);
      min-block-size: 0;
    }
    .flags {
      display: flex;
      flex-wrap: wrap;
      gap: var(--cng-space-2);
    }
    .text {
      min-block-size: 50vh;
      font-family: var(--cng-font-mono);
      font-size: var(--cng-fs-small);
    }
    .row {
      display: flex;
      flex-wrap: wrap;
      gap: var(--cng-space-4);
      align-items: end;
    }
    .store {
      display: flex;
      flex-wrap: wrap;
      gap: var(--cng-space-4);
      align-items: end;
    }
    .depts {
      display: flex;
      flex-wrap: wrap;
      gap: var(--cng-space-3);
      margin: 0;
      padding: 0;
      border: 0;
    }
    .depts legend {
      margin-block-end: var(--cng-space-2);
      font-weight: 600;
    }
    .store cng-form-field {
      flex: 1;
      min-inline-size: 16rem;
    }
    @media (max-width: 900px) {
      .layout {
        grid-template-columns: 1fr;
      }
      .pages {
        grid-auto-flow: column;
        overflow-x: auto;
      }
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ImportReviewPage {
  readonly id = input.required<string>();

  private readonly api = inject(ImportsApi);
  private readonly router = inject(Router);
  private readonly notifications = inject(Notifications);
  protected readonly i18n = inject(I18n);
  protected readonly detail = signal<ImportDetail | null>(null);
  protected readonly current = signal(1);
  protected readonly text = signal("");
  protected readonly printed = signal(0);
  protected readonly skip = signal(false);
  protected readonly docTitle = signal("");
  protected readonly imageUrl = signal<string | null>(null);
  protected readonly departments = signal<readonly Department[]>([]);
  protected readonly chosen = signal<readonly string[]>([]);
  private readonly knowledge = inject(KnowledgeApi);
  protected readonly busy = signal(false);
  protected readonly error = signal<string | null>(null);

  protected readonly heading = computed(() => {
    const d = this.detail();
    return d ? sourceLabel(d) : this.i18n.t("imports.title");
  });
  protected readonly page = computed<ImportPage | null>(
    () => this.detail()?.pages.find((p) => p.position === this.current()) ?? null,
  );
  protected readonly editable = computed(() => this.detail()?.status === "ready");
  protected readonly dirty = computed(() => {
    const p = this.page();
    return (
      p !== null &&
      (p.text !== this.text() || p.printed_page !== this.printed() || p.skip !== this.skip())
    );
  });

  constructor() {
    effect(() => {
      const id = this.id();
      untracked(() => void this.load(id));
    });
    effect(() => {
      const p = this.page();
      untracked(() => {
        this.text.set(p?.text ?? "");
        this.printed.set(p?.printed_page ?? 0);
        this.skip.set(p?.skip ?? false);
      });
    });
    effect(() => {
      const p = this.page();
      const id = this.id();
      untracked(() => void this.loadImage(id, p));
    });
    const timer = setInterval(() => {
      const s = this.detail()?.status;
      if (s === "queued" || s === "processing") void this.load(this.id(), true);
    }, 3000);
    inject(DestroyRef).onDestroy(() => {
      clearInterval(timer);
      this.setImage(null);
    });
  }

  private async load(id: string, quiet = false): Promise<void> {
    try {
      const d = await this.api.get(id);
      this.detail.set(d);
      if (!quiet && this.docTitle() === "") this.docTitle.set(d.title || d.book?.title || "");
      if (!quiet) {
        this.chosen.set(d.departments);
        if (this.departments().length === 0) {
          this.departments.set(
            (await this.knowledge.departments()).filter((x) => x.system_slug === ""),
          );
        }
      }
      this.error.set(null);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    }
  }

  private setImage(url: string | null): void {
    const old = this.imageUrl();
    if (old) URL.revokeObjectURL(old);
    this.imageUrl.set(url);
  }

  private async loadImage(id: string, p: ImportPage | null): Promise<void> {
    if (!p?.has_image) {
      this.setImage(null);
      return;
    }
    try {
      const blob = await this.api.image(id, p.position);
      if (this.page()?.position === p.position) this.setImage(URL.createObjectURL(blob));
    } catch {
      this.setImage(null);
    }
  }

  protected stateText(d: ImportDetail): string {
    const state = this.i18n.t(STATE_LABEL[d.status]);
    return d.status === "processing" && d.progress ? `${state}: ${d.progress}` : state;
  }

  protected select(position: number): void {
    this.current.set(position);
  }

  protected toggle(name: string, on: boolean): void {
    this.chosen.update((s) => (on ? [...s, name] : s.filter((x) => x !== name)));
  }

  protected round(n: number): number {
    return Math.round(n);
  }

  protected val(event: Event): string {
    return event.target instanceof HTMLInputElement ? event.target.value : "";
  }

  protected area(event: Event): string {
    return event.target instanceof HTMLTextAreaElement ? event.target.value : "";
  }

  protected num(event: Event): number {
    const n = Number.parseInt(this.val(event), 10);
    return Number.isFinite(n) ? n : 0;
  }

  protected checked(event: Event): boolean {
    return event.target instanceof HTMLInputElement && event.target.checked;
  }

  protected async savePage(): Promise<void> {
    const p = this.page();
    if (!p) return;
    await this.run(async () => {
      await this.api.updatePage(this.id(), p.position, {
        ...(p.text !== this.text() ? { text: this.text() } : {}),
        ...(p.printed_page !== this.printed() ? { printed_page: this.printed() } : {}),
        ...(p.skip !== this.skip() ? { skip: this.skip() } : {}),
      });
      this.notifications.show({ status: "positive", title: this.i18n.t("imports.review.saved") });
      await this.load(this.id(), true);
    });
  }

  protected async store(): Promise<void> {
    await this.run(async () => {
      const docId = await this.api.store(this.id(), this.docTitle().trim(), this.chosen());
      this.notifications.show({ status: "positive", title: this.i18n.t("imports.review.stored") });
      await this.router.navigate(["/documents", docId]);
    });
  }

  protected async remove(): Promise<void> {
    if (!confirm(this.i18n.t("imports.review.deleteConfirm"))) return;
    await this.run(async () => {
      await this.api.remove(this.id());
      await this.router.navigate(["/imports"]);
    });
  }

  private async run(action: () => Promise<void>): Promise<void> {
    this.busy.set(true);
    this.error.set(null);
    try {
      await action();
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.busy.set(false);
    }
  }
}
