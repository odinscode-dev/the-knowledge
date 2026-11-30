import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  inject,
  input,
  signal,
  untracked,
} from "@angular/core";
import {
  Alert,
  Button,
  DataGrid,
  DataGridCellTemplate,
  type DataGridColumn,
  FileUpload,
  Notifications,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../i18n/i18n";
import { ConfirmDialog } from "../../shared/confirm-dialog";
import { type Attachment, attachmentDownloadUrl, KnowledgeApi } from "../knowledge/api";
import { DocumentApi } from "./api";

/** The largest attachment the server takes (backend ingest.MaxAttachmentBytes). */
const MAX_ATTACHMENT_BYTES = 100 * 1024 * 1024;

/**
 * The files kept with the document: open one, and, for whoever may change the document, attach
 * another or delete one.
 */
@Component({
  selector: "app-attachments-tab",
  imports: [
    Alert,
    Button,
    ConfirmDialog,
    DataGrid,
    DataGridCellTemplate,
    FileUpload,
    TranslatePipe,
  ],
  templateUrl: "./attachments-tab.html",
  styleUrl: "./tab.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AttachmentsTab {
  readonly documentId = input.required<string>();
  readonly canEdit = input(false);

  private readonly knowledge = inject(KnowledgeApi);
  private readonly api = inject(DocumentApi);
  private readonly notifications = inject(Notifications);
  protected readonly i18n = inject(I18n);

  protected readonly attachments = signal<readonly Attachment[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal<string | null>(null);
  protected readonly files = signal<readonly File[]>([]);
  protected readonly uploading = signal(false);
  protected readonly deleting = signal<Attachment | null>(null);
  protected readonly confirmOpen = signal(false);
  protected readonly maxSize = MAX_ATTACHMENT_BYTES;
  protected readonly rowId = (a: Attachment): string => a.id;
  protected readonly url = attachmentDownloadUrl;

  protected readonly columns = computed<readonly DataGridColumn<Attachment>[]>(() => {
    this.i18n.language();
    return [
      {
        id: "name",
        header: this.i18n.t("document.attachments.name"),
        value: (a) => a.filename || this.i18n.t("knowledge.viewer.unnamedFile"),
      },
      {
        id: "type",
        header: this.i18n.t("document.attachments.type"),
        value: (a) => a.content_type,
      },
      {
        id: "size",
        header: this.i18n.t("document.attachments.size"),
        value: (a) => a.size_bytes,
        type: "number",
        width: "8rem",
      },
      {
        id: "by",
        header: this.i18n.t("document.attachments.by"),
        value: (a) => a.created_by_name ?? "",
      },
      {
        id: "at",
        header: this.i18n.t("document.attachments.at"),
        value: (a) => a.created_at,
        width: "12rem",
      },
      ...(this.canEdit()
        ? [{ id: "delete", header: "", value: () => "", sortable: false, width: "7rem" }]
        : []),
    ];
  });

  constructor() {
    effect(() => {
      this.documentId();
      untracked(() => void this.reload());
    });
  }

  protected async reload(): Promise<void> {
    try {
      this.attachments.set(await this.knowledge.attachments(this.documentId()));
      this.error.set(null);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.loading.set(false);
    }
  }

  protected async upload(): Promise<void> {
    const file = this.files()[0];
    if (file === undefined) return;
    this.uploading.set(true);
    try {
      await this.api.uploadAttachment(this.documentId(), file);
      this.files.set([]);
      this.notifications.show({
        status: "positive",
        title: this.i18n.t("document.attachments.added"),
      });
      await this.reload();
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.uploading.set(false);
    }
  }

  protected ask(attachment: Attachment): void {
    this.deleting.set(attachment);
    this.confirmOpen.set(true);
  }

  protected readonly remove = async (): Promise<void> => {
    const attachment = this.deleting();
    if (attachment === null) return;
    await this.api.deleteAttachment(this.documentId(), attachment.id);
    this.notifications.show({
      status: "positive",
      title: this.i18n.t("document.attachments.deleted"),
    });
    await this.reload();
  };

  protected readonly deleteMessage = computed(() =>
    this.i18n.t("document.attachments.deleteMessage", { name: this.deleting()?.filename ?? "" }),
  );

  protected size(bytes: number): string {
    return this.i18n.bytes(bytes);
  }
}
