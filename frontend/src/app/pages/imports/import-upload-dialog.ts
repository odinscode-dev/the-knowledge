import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  inject,
  model,
  output,
  signal,
  untracked,
} from "@angular/core";
import {
  Alert,
  Button,
  Checkbox,
  Choice,
  FileUpload,
  FormField,
  Input,
  Modal,
  ModalFooter,
  Radio,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../i18n/i18n";
import { type Department, KnowledgeApi } from "../knowledge/api";
import { type Book, type ImportSummary, ImportsApi } from "./api";

const ACCEPT = "application/pdf,image/jpeg,image/png,image/tiff,image/webp,image/bmp";

/**
 * Upload the files of one work (a book chapter in several PDFs, photos of worksheets) with its
 * source: a book with title, edition and the printed number of the first page, or a title that
 * names the source. Files are read in the order shown.
 */
@Component({
  selector: "app-import-upload-dialog",
  imports: [
    Alert,
    Button,
    Checkbox,
    Choice,
    FileUpload,
    FormField,
    Input,
    Modal,
    ModalFooter,
    Radio,
    TranslatePipe,
  ],
  template: `
    <cng-modal
      [open]="open()"
      (openChange)="close($event)"
      [heading]="'imports.upload.heading' | t"
      size="medium"
      [dismissible]="!busy()"
      [closeLabel]="'common.cancel' | t"
    >
      <div class="form">
        <cng-file-upload
          [label]="'imports.upload.files' | t"
          [files]="files()"
          (filesChange)="files.set($event)"
          [multiple]="true"
          [accept]="accept"
          [disabled]="busy()"
          [locale]="i18n.locale()"
          [chooseText]="'knowledge.upload.choose' | t"
          [dropText]="'knowledge.upload.drop' | t"
        />
        @if (files().length > 1) {
          <fieldset class="order">
            <legend>{{ "imports.upload.order" | t }}</legend>
            <ol>
              @for (f of files(); track $index; let i = $index; let last = $last) {
                <li>
                  <span class="name">{{ f.name }}</span>
                  <button cngButton="ghost" type="button" [disabled]="busy() || i === 0" (click)="move(i, -1)">
                    {{ "imports.upload.up" | t }}
                  </button>
                  <button cngButton="ghost" type="button" [disabled]="busy() || last" (click)="move(i, 1)">
                    {{ "imports.upload.down" | t }}
                  </button>
                </li>
              }
            </ol>
          </fieldset>
        }

        <fieldset class="kind">
          <legend>{{ "imports.upload.sourceKind" | t }}</legend>
          <label cngChoice>
            <input type="radio" cngRadio name="kind" [checked]="isBook()" (change)="isBook.set(true)" [disabled]="busy()" />
            {{ "imports.upload.book" | t }}
          </label>
          <label cngChoice>
            <input type="radio" cngRadio name="kind" [checked]="!isBook()" (change)="isBook.set(false)" [disabled]="busy()" />
            {{ "imports.upload.other" | t }}
          </label>
        </fieldset>

        @if (isBook()) {
          <cng-form-field [label]="'imports.upload.bookTitle' | t">
            <input cngInput list="tk-books" [disabled]="busy()" [value]="bookTitle()" (input)="bookTitle.set(val($event)); pickBook()" />
          </cng-form-field>
          <datalist id="tk-books">
            @for (b of books(); track b.title + b.edition) {
              <option [value]="b.title">{{ b.edition }}</option>
            }
          </datalist>
          <cng-form-field [label]="'imports.upload.edition' | t">
            <input cngInput [disabled]="busy()" [placeholder]="'imports.upload.editionPlaceholder' | t" [value]="edition()" (input)="edition.set(val($event))" />
          </cng-form-field>
          <cng-form-field [label]="'imports.upload.firstPage' | t">
            <input cngInput type="number" min="1" [disabled]="busy()" [value]="firstPage()" (input)="firstPage.set(num($event))" />
          </cng-form-field>
          <cng-form-field [label]="'imports.upload.docTitleOptional' | t">
            <input cngInput [disabled]="busy()" [value]="title()" (input)="title.set(val($event))" />
          </cng-form-field>
        } @else {
          <cng-form-field [label]="'imports.upload.docTitle' | t">
            <input cngInput [disabled]="busy()" [placeholder]="'imports.upload.docTitleHint' | t" [value]="title()" (input)="title.set(val($event))" />
          </cng-form-field>
          <p class="hint">{{ "imports.upload.docTitleHint" | t }}</p>
        }

        @if (departments().length > 0) {
          <fieldset class="depts">
            <legend>{{ "imports.upload.departments" | t }}</legend>
            @for (d of departments(); track d.id) {
              <label cngChoice>
                <input type="checkbox" cngCheckbox [disabled]="busy()" [checked]="selected().includes(d.name)" (change)="toggle(d.name, checked($event))" />
                {{ d.name }}
              </label>
            }
          </fieldset>
        }
        <p class="hint">{{ "imports.upload.privateHint" | t }}</p>
        @if (error(); as text) {
          <cng-alert status="negative">{{ text }}</cng-alert>
        }
      </div>
      <ng-container cngModalFooter>
        <button cngButton="ghost" type="button" [disabled]="busy()" (click)="open.set(false)">
          {{ "common.cancel" | t }}
        </button>
        <button cngButton="primary" type="button" [disabled]="!canSubmit()" (click)="submit()">
          {{ "imports.upload.submit" | t }}
        </button>
      </ng-container>
    </cng-modal>
  `,
  styles: `
    .form {
      display: grid;
      gap: var(--cng-space-4);
    }
    fieldset {
      display: grid;
      gap: var(--cng-space-2);
      margin: 0;
      padding: 0;
      border: 0;
    }
    legend {
      margin-block-end: var(--cng-space-2);
      font-weight: 600;
    }
    .kind {
      grid-auto-flow: column;
      justify-content: start;
      gap: var(--cng-space-5);
    }
    ol {
      display: grid;
      gap: var(--cng-space-1);
      margin: 0;
      padding-inline-start: var(--cng-space-5);
    }
    li {
      display: flex;
      gap: var(--cng-space-2);
      align-items: center;
    }
    .name {
      flex: 1;
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
    }
    .hint {
      margin: 0;
      color: var(--cng-text-secondary);
      font-size: var(--cng-fs-small);
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ImportUploadDialog {
  readonly open = model(false);
  readonly created = output<ImportSummary>();

  private readonly api = inject(ImportsApi);
  private readonly knowledge = inject(KnowledgeApi);
  protected readonly i18n = inject(I18n);
  protected readonly accept = ACCEPT;

  protected readonly files = signal<readonly File[]>([]);
  protected readonly isBook = signal(true);
  protected readonly bookTitle = signal("");
  protected readonly edition = signal("");
  protected readonly firstPage = signal(1);
  protected readonly title = signal("");
  protected readonly selected = signal<readonly string[]>([]);
  protected readonly books = signal<readonly Book[]>([]);
  protected readonly departments = signal<readonly Department[]>([]);
  protected readonly busy = signal(false);
  protected readonly error = signal<string | null>(null);

  protected readonly canSubmit = computed(() => {
    if (this.busy() || this.files().length === 0) return false;
    if (this.isBook())
      return (
        this.bookTitle().trim() !== "" && this.edition().trim() !== "" && this.firstPage() >= 1
      );
    return this.title().trim() !== "";
  });

  constructor() {
    effect(() => {
      if (!this.open()) return;
      untracked(() => {
        this.files.set([]);
        this.bookTitle.set("");
        this.edition.set("");
        this.firstPage.set(1);
        this.title.set("");
        this.selected.set([]);
        this.error.set(null);
        void this.loadChoices();
      });
    });
  }

  private async loadChoices(): Promise<void> {
    try {
      const [books, depts] = await Promise.all([this.api.books(), this.knowledge.departments()]);
      this.books.set(books);
      this.departments.set(depts.filter((d) => d.system_slug === ""));
    } catch (e) {
      this.error.set(this.i18n.error(e));
    }
  }

  /** A known book's edition is filled in when its title is picked. */
  protected pickBook(): void {
    const b = this.books().find((x) => x.title === this.bookTitle());
    if (b && this.edition() === "") this.edition.set(b.edition);
  }

  protected move(i: number, by: number): void {
    const list = [...this.files()];
    const j = i + by;
    if (j < 0 || j >= list.length) return;
    [list[i], list[j]] = [list[j] as File, list[i] as File];
    this.files.set(list);
  }

  protected val(event: Event): string {
    return event.target instanceof HTMLInputElement ? event.target.value : "";
  }

  protected num(event: Event): number {
    const n = Number.parseInt(this.val(event), 10);
    return Number.isFinite(n) ? n : 0;
  }

  protected checked(event: Event): boolean {
    return event.target instanceof HTMLInputElement && event.target.checked;
  }

  protected toggle(name: string, on: boolean): void {
    this.selected.update((s) => (on ? [...s, name] : s.filter((x) => x !== name)));
  }

  protected close(open: boolean): void {
    if (!open && !this.busy()) this.open.set(false);
  }

  protected async submit(): Promise<void> {
    this.busy.set(true);
    this.error.set(null);
    try {
      const book = this.isBook()
        ? { title: this.bookTitle().trim(), edition: this.edition().trim() }
        : null;
      const created = await this.api.create({
        files: this.files(),
        title: this.title().trim(),
        book,
        firstPage: this.isBook() ? this.firstPage() : 1,
        departments: this.selected(),
      });
      this.open.set(false);
      this.created.emit(created);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.busy.set(false);
    }
  }
}
