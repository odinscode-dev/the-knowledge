import { ChangeDetectionStrategy, Component, computed, inject, signal } from "@angular/core";
import {
  Alert,
  Button,
  DataGrid,
  DataGridCellTemplate,
  type DataGridColumn,
  Notifications,
  Page,
} from "@odinscode/carbide-ng-core";
import * as v from "valibot";
import { Api } from "../../api/http";
import { Session } from "../../api/session";
import { I18n, TranslatePipe } from "../../i18n/i18n";
import { list, maybe } from "../../lib/schemas";
import { ConfirmDialog } from "../../shared/confirm-dialog";

/** One document in the trash, as `GET /api/v1/trash` lists it. */
const TrashedDocumentSchema = v.object({
  id: v.string(),
  title: v.string(),
  content_type: v.string(),
  created_by_name: maybe(v.string()),
  deleted_at: v.string(),
  deleted_by_name: maybe(v.string()),
  purge_after: v.string(),
  chunk_count: v.number(),
});
type TrashedDocument = v.InferOutput<typeof TrashedDocumentSchema>;

const id = encodeURIComponent;

/**
 * The deleted documents: hidden from everyone, kept until the retention period (settings)
 * ends or an admin removes one for good. The trash shows everything to an admin or supervisor and
 * only their own deleted documents to everyone else.
 */
@Component({
  selector: "app-trash",
  imports: [Alert, Button, ConfirmDialog, DataGrid, DataGridCellTemplate, Page, TranslatePipe],
  template: `
    <cng-page fill [heading]="'trash.title' | t">
      <p class="hint">{{ "trash.hint" | t }}</p>
      @if (error(); as text) {
        <cng-alert status="negative">{{ text }}</cng-alert>
      }
      <cng-data-grid
        class="grid"
        [label]="'trash.title' | t"
        [columns]="columns()"
        [rows]="documents()"
        [rowId]="rowId"
        [locale]="i18n.locale()"
        [loading]="loading()"
        [loadingText]="'common.loading' | t"
        [emptyText]="'trash.empty' | t"
      >
        <ng-template cngDataGridCell="actions" [cngDataGridCellOf]="documents()" let-row>
          <button
            cngButton="ghost"
            type="button"
            [attr.aria-label]="'trash.restoreNamed' | t: { name: row.title }"
            (click)="restore(row)"
          >
            {{ "trash.restore" | t }}
          </button>
          @if (canPurge()) {
            <button
              cngButton="ghost"
              type="button"
              [attr.aria-label]="'trash.purgeNamed' | t: { name: row.title }"
              (click)="askPurge(row)"
            >
              {{ "trash.purge" | t }}
            </button>
          }
        </ng-template>
      </cng-data-grid>
    </cng-page>

    <app-confirm-dialog
      [(open)]="purgeOpen"
      [heading]="'trash.purge.title' | t"
      [message]="purgeMessage()"
      [confirmText]="'trash.purge' | t"
      danger
      [action]="purge"
    />
  `,
  styles: `
    :host {
      display: contents;
    }
    .hint {
      margin: 0 0 var(--cng-space-4);
      color: var(--cng-text-secondary);
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TrashPage {
  private readonly api = inject(Api);
  private readonly notifications = inject(Notifications);
  private readonly session = inject(Session);
  protected readonly i18n = inject(I18n);

  protected readonly documents = signal<readonly TrashedDocument[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal<string | null>(null);
  protected readonly purging = signal<TrashedDocument | null>(null);
  protected readonly purgeOpen = signal(false);
  protected readonly rowId = (d: TrashedDocument): string => d.id;

  /** Admin and supervisor remove a document for good; everyone else only restores their own. */
  protected readonly canPurge = this.session.canApprove;

  protected readonly columns = computed<readonly DataGridColumn<TrashedDocument>[]>(() => {
    this.i18n.language();
    return [
      { id: "title", header: this.i18n.t("trash.col.title"), value: (d) => d.title },
      {
        id: "by",
        header: this.i18n.t("trash.col.deletedBy"),
        value: (d) => d.deleted_by_name ?? "—",
      },
      {
        id: "at",
        header: this.i18n.t("trash.col.deletedAt"),
        value: (d) => d.deleted_at,
        width: "12rem",
      },
      {
        id: "purgeAfter",
        header: this.i18n.t("trash.col.purgeAfter"),
        value: (d) => d.purge_after,
        width: "12rem",
      },
      { id: "actions", header: "", value: () => "", sortable: false, width: "16rem" },
    ];
  });

  protected readonly purgeMessage = computed(() =>
    this.i18n.t("trash.purge.message", { title: this.purging()?.title ?? "" }),
  );

  constructor() {
    void this.reload();
  }

  protected async reload(): Promise<void> {
    try {
      const body = await this.api.get(
        "/api/v1/trash",
        v.object({ documents: list(TrashedDocumentSchema) }),
        "could not load the trash",
      );
      this.documents.set(body.documents);
      this.error.set(null);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.loading.set(false);
    }
  }

  /** Takes a document out of the trash: its creator or an admin/supervisor. */
  protected async restore(doc: TrashedDocument): Promise<void> {
    try {
      await this.api.send(
        "POST",
        `/api/v1/trash/${id(doc.id)}/restore`,
        undefined,
        "could not restore the document",
      );
      this.notifications.show({ status: "positive", title: this.i18n.t("trash.restored") });
      await this.reload();
    } catch (e) {
      this.error.set(this.i18n.error(e));
    }
  }

  protected askPurge(doc: TrashedDocument): void {
    this.purging.set(doc);
    this.purgeOpen.set(true);
  }

  /** Removes a document for good, with its files and relations. No undo. */
  protected readonly purge = async (): Promise<void> => {
    const doc = this.purging();
    if (doc === null) return;
    await this.api.send(
      "DELETE",
      `/api/v1/trash/${id(doc.id)}`,
      undefined,
      "could not remove the document",
    );
    this.notifications.show({ status: "positive", title: this.i18n.t("trash.purged") });
    await this.reload();
  };
}
