import {
  ChangeDetectionStrategy,
  Component,
  computed,
  inject,
  input,
  output,
  signal,
} from "@angular/core";
import {
  Alert,
  Button,
  DataGrid,
  DataGridCellTemplate,
  type DataGridColumn,
  Modal,
  ModalFooter,
  Notifications,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../i18n/i18n";
import { ConfirmDialog } from "../../shared/confirm-dialog";
import { PassageBody } from "../../shared/passage-body";
import type { DocumentDetail } from "../knowledge/api";
import { DocumentApi, type DocumentVersion } from "./api";
import { isMarkdownDocument } from "./text-tab";

/** One row: the live document on top, then the archived versions it replaced, newest first. */
interface VersionRow {
  number: number;
  title: string;
  changedBy: string;
  /** When this state stopped being the current one; null for the live one. */
  replacedAt: string | null;
  passages: number;
  current: boolean;
}

/**
 * A document's history: every state an edit replaced, which can be read, made current again
 * (whoever may change the document) or deleted for good (admin/supervisor).
 */
@Component({
  selector: "app-versions-tab",
  imports: [
    Alert,
    Button,
    ConfirmDialog,
    DataGrid,
    DataGridCellTemplate,
    Modal,
    ModalFooter,
    PassageBody,
    TranslatePipe,
  ],
  templateUrl: "./versions-tab.html",
  styleUrl: "./tab.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class VersionsTab {
  readonly detail = input.required<DocumentDetail>();
  readonly versions = input.required<readonly DocumentVersion[]>();
  /** The number the live document has: one past the newest archived version. */
  readonly currentNumber = input.required<number>();
  /** After a restore or a purge the document and its history have changed. */
  readonly changed = output<void>();

  private readonly api = inject(DocumentApi);
  private readonly notifications = inject(Notifications);
  protected readonly i18n = inject(I18n);

  protected readonly viewing = signal<DocumentVersion | null>(null);
  protected readonly viewOpen = signal(false);
  protected readonly error = signal<string | null>(null);
  protected readonly restoring = signal<number | null>(null);
  protected readonly restoreOpen = signal(false);
  protected readonly purging = signal<number | null>(null);
  protected readonly purgeOpen = signal(false);
  protected readonly rowId = (r: VersionRow): string => String(r.number);

  protected readonly rows = computed<VersionRow[]>(() => [
    {
      number: this.currentNumber(),
      title: this.detail().title,
      changedBy: "",
      replacedAt: null,
      passages: this.detail().chunk_count,
      current: true,
    },
    ...this.versions().map((v) => ({
      number: v.version_number,
      title: v.title,
      changedBy: v.changed_by_name ?? "",
      replacedAt: v.superseded_at,
      passages: v.chunk_count,
      current: false,
    })),
  ]);

  protected readonly columns = computed<readonly DataGridColumn<VersionRow>[]>(() => {
    this.i18n.language();
    return [
      {
        id: "number",
        header: this.i18n.t("document.versions.number"),
        value: (r) => r.number,
        width: "9rem",
      },
      { id: "title", header: this.i18n.t("document.versions.title"), value: (r) => r.title },
      { id: "by", header: this.i18n.t("document.versions.by"), value: (r) => r.changedBy },
      {
        id: "at",
        header: this.i18n.t("document.versions.at"),
        value: (r) => r.replacedAt ?? "",
        width: "12rem",
      },
      {
        id: "passages",
        header: this.i18n.t("document.versions.passages"),
        value: (r) => r.passages,
        type: "number",
        width: "7rem",
      },
      { id: "actions", header: "", value: () => "", sortable: false, width: "18rem" },
    ];
  });

  protected readonly viewingMarkdown = computed(() => {
    const v = this.viewing();
    if (v === null) return false;
    return (
      v.content_type === "text/markdown" ||
      (v.content_type === undefined && isMarkdownDocument(this.detail()))
    );
  });
  protected readonly viewTitle = computed(() => {
    const v = this.viewing();
    return v === null
      ? ""
      : this.i18n.t("document.versions.viewTitle", { number: v.version_number, title: v.title });
  });
  protected readonly restoreTitle = computed(() =>
    this.i18n.t("document.versions.restoreTitle", { number: this.restoring() ?? 0 }),
  );
  protected readonly restoreMessage = computed(() =>
    this.i18n.t("document.versions.restoreMessage", { number: this.restoring() ?? 0 }),
  );
  protected readonly purgeTitle = computed(() =>
    this.i18n.t("document.versions.deleteTitle", { number: this.purging() ?? 0 }),
  );
  protected readonly purgeMessage = computed(() =>
    this.i18n.t("document.versions.deleteMessage", { number: this.purging() ?? 0 }),
  );

  protected async view(row: VersionRow): Promise<void> {
    this.error.set(null);
    try {
      this.viewing.set(await this.api.version(this.detail().document_id, row.number));
      this.viewOpen.set(true);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    }
  }

  protected askRestore(row: VersionRow): void {
    this.restoring.set(row.number);
    this.restoreOpen.set(true);
  }

  protected askPurge(row: VersionRow): void {
    this.purging.set(row.number);
    this.purgeOpen.set(true);
  }

  protected readonly restore = async (): Promise<void> => {
    const number = this.restoring();
    if (number === null) return;
    await this.api.restoreVersion(this.detail().document_id, number);
    this.notifications.show({
      status: "positive",
      title: this.i18n.t("document.versions.restored"),
    });
    this.changed.emit();
  };

  protected readonly purge = async (): Promise<void> => {
    const number = this.purging();
    if (number === null) return;
    await this.api.purgeVersion(this.detail().document_id, number);
    this.notifications.show({
      status: "positive",
      title: this.i18n.t("document.versions.deleted"),
    });
    this.changed.emit();
  };
}
