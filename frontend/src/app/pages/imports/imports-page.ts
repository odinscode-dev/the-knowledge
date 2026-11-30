import {
  ChangeDetectionStrategy,
  Component,
  computed,
  DestroyRef,
  inject,
  signal,
} from "@angular/core";
import { Router } from "@angular/router";
import {
  Alert,
  Button,
  DataGrid,
  DataGridCellTemplate,
  type DataGridColumn,
  Page,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../i18n/i18n";
import type { MessageKey } from "../../i18n/translate";
import { type ImportState, type ImportSummary, ImportsApi } from "./api";
import { ImportUploadDialog } from "./import-upload-dialog";

export const STATE_LABEL: Record<ImportState, MessageKey> = {
  queued: "imports.status.queued",
  processing: "imports.status.processing",
  ready: "imports.status.ready",
  failed: "imports.status.failed",
  done: "imports.status.done",
};

export function sourceLabel(im: Pick<ImportSummary, "title" | "book">): string {
  if (im.book)
    return im.title
      ? `${im.title} (${im.book.title}, ${im.book.edition})`
      : `${im.book.title}, ${im.book.edition}`;
  return im.title;
}

/** Scan imports: what was uploaded, how far it has been read, what needs a look. */
@Component({
  selector: "app-imports-page",
  imports: [Alert, Button, DataGrid, DataGridCellTemplate, ImportUploadDialog, Page, TranslatePipe],
  template: `
    <cng-page fill [heading]="'imports.title' | t">
      <button cngPageActions cngButton="primary" type="button" (click)="uploadOpen.set(true)">
        {{ "imports.new" | t }}
      </button>
      <p class="note">{{ "imports.intro" | t }}</p>
      @if (error(); as text) {
        <cng-alert status="negative">{{ text }}</cng-alert>
      }
      <cng-data-grid
        [label]="'imports.title' | t"
        [columns]="columns()"
        [rows]="imports()"
        [rowId]="rowId"
        [locale]="i18n.locale()"
        [loading]="loading()"
        [loadingText]="'common.loading' | t"
        [emptyText]="'imports.empty' | t"
      >
        <ng-template cngDataGridCell="actions" [cngDataGridCellOf]="imports()" let-row>
          <button
            cngButton="ghost"
            type="button"
            [attr.aria-label]="'imports.openNamed' | t: { name: source(row) }"
            (click)="show(row)"
          >
            {{ "imports.open" | t }}
          </button>
        </ng-template>
      </cng-data-grid>
    </cng-page>
    <app-import-upload-dialog [(open)]="uploadOpen" (created)="reload()" />
  `,
  styles: `
    :host {
      display: contents;
    }
    .note {
      margin: 0;
      color: var(--cng-text-secondary);
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ImportsPage {
  private readonly api = inject(ImportsApi);
  private readonly router = inject(Router);
  protected readonly i18n = inject(I18n);
  protected readonly imports = signal<readonly ImportSummary[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal<string | null>(null);
  protected readonly uploadOpen = signal(false);
  protected readonly rowId = (im: ImportSummary): string => im.id;
  protected readonly source = sourceLabel;

  protected readonly columns = computed<readonly DataGridColumn<ImportSummary>[]>(() => {
    this.i18n.language();
    return [
      {
        id: "source",
        header: this.i18n.t("imports.column.source"),
        value: (im) => sourceLabel(im),
      },
      {
        id: "status",
        header: this.i18n.t("imports.column.status"),
        value: (im) =>
          this.i18n.t(STATE_LABEL[im.status]) +
          (im.status === "processing" && im.progress ? ` (${im.progress})` : ""),
        width: "14rem",
      },
      {
        id: "pages",
        header: this.i18n.t("imports.column.pages"),
        value: (im) => this.i18n.number(im.pages),
        width: "7rem",
      },
      {
        id: "uncertain",
        header: this.i18n.t("imports.column.uncertain"),
        value: (im) => this.i18n.number(im.low_confidence),
        width: "8rem",
      },
      {
        id: "created",
        header: this.i18n.t("imports.column.created"),
        value: (im) => this.i18n.dateTime(im.created_at),
        width: "11rem",
      },
      { id: "actions", header: "", value: () => "", sortable: false, width: "7rem" },
    ];
  });

  constructor() {
    void this.reload();
    // While something is being read, look again every few seconds.
    const timer = setInterval(() => {
      if (this.imports().some((im) => im.status === "queued" || im.status === "processing"))
        void this.reload(true);
    }, 3000);
    inject(DestroyRef).onDestroy(() => clearInterval(timer));
  }

  protected async reload(quiet = false): Promise<void> {
    if (!quiet) this.loading.set(true);
    try {
      this.imports.set(await this.api.list());
      this.error.set(null);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.loading.set(false);
    }
  }

  protected show(im: ImportSummary): void {
    void this.router.navigate(["/imports", im.id]);
  }
}
