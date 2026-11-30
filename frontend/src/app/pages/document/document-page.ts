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
import { Router, RouterLink } from "@angular/router";
import {
  Alert,
  Badge,
  Button,
  Notifications,
  Page,
  PageActions,
  PageStatus,
  Tab,
  Tabs,
  type ValueItem,
  ValueList,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../i18n/i18n";
import { ConfirmDialog } from "../../shared/confirm-dialog";
import {
  type Department,
  type DocumentDepartmentRef,
  type DocumentDetail,
  KnowledgeApi,
} from "../knowledge/api";
import { lapseOf } from "../knowledge/lapse";
import { DocumentApi, type DocumentVersion } from "./api";
import { AttachmentsTab } from "./attachments-tab";
import { DepartmentsDialog } from "./departments-dialog";
import { EditTab } from "./edit-tab";
import { type DraftProblem, draftFrom, type EditDraft, updateFrom } from "./editDraft";
import { OriginalDialog } from "./original-dialog";
import { RejectDialog } from "./reject-dialog";
import { RelationsTab } from "./relations-tab";
import { PassagesTab, TextTab } from "./text-tab";
import { ValidityDialog } from "./validity-dialog";
import { VersionsTab } from "./versions-tab";

export const DOCUMENT_TABS = ["text", "passages", "attachments", "versions", "relations"] as const;
export type DocumentTab = (typeof DOCUMENT_TABS)[number];

/**
 * A document's own page, as a Fiori object page: title zone with its state and actions, a
 * header of key facts, and tabs for its text, passages, attachments, versions and relations.
 * Every action is offered only where the server says the caller may take it
 * (`DocumentDetail.permissions`). Editing happens in place: the tabs give way to the editor, the
 * title zone to save and cancel. The open tab lives in the address, so it can be linked to.
 */
@Component({
  selector: "app-document-page",
  imports: [
    Alert,
    AttachmentsTab,
    Badge,
    Button,
    ConfirmDialog,
    DepartmentsDialog,
    EditTab,
    OriginalDialog,
    Page,
    PageActions,
    PageStatus,
    PassagesTab,
    RejectDialog,
    RelationsTab,
    RouterLink,
    Tab,
    Tabs,
    TextTab,
    TranslatePipe,
    ValidityDialog,
    ValueList,
    VersionsTab,
  ],
  templateUrl: "./document-page.html",
  styleUrl: "./document-page.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DocumentPage {
  /** Both come from the address (`/documents/:id/:tab`). */
  readonly id = input.required<string>();
  readonly tab = input<string>();

  private readonly knowledge = inject(KnowledgeApi);
  private readonly api = inject(DocumentApi);
  private readonly router = inject(Router);
  private readonly notifications = inject(Notifications);
  protected readonly i18n = inject(I18n);

  protected readonly detail = signal<DocumentDetail | null>(null);
  protected readonly loadError = signal<string | null>(null);
  protected readonly docDepts = signal<readonly DocumentDepartmentRef[]>([]);
  protected readonly departments = signal<readonly Department[]>([]);
  protected readonly versions = signal<readonly DocumentVersion[]>([]);

  protected readonly draft = signal<EditDraft | null>(null);
  protected readonly saving = signal(false);
  protected readonly saveError = signal<string | null>(null);
  protected readonly approving = signal(false);

  protected readonly rejectOpen = signal(false);
  protected readonly departmentsOpen = signal(false);
  protected readonly originalOpen = signal(false);
  protected readonly validityOpen = signal(false);
  protected readonly deleteOpen = signal(false);

  protected readonly documentTabs = DOCUMENT_TABS;

  protected readonly selectedTab = computed<DocumentTab>(
    () => DOCUMENT_TABS.find((t) => t === this.tab()) ?? "text",
  );

  /**
   * The live document is one past the highest number ever archived (the server's counter):
   * purged numbers are never reused, so the newest remaining version can be lower.
   */
  protected readonly currentNumber = computed(
    () =>
      Math.max(this.detail()?.version_counter ?? 0, this.versions()[0]?.version_number ?? 0) + 1,
  );

  protected readonly lapse = computed(() => {
    const d = this.detail();
    return d === null ? null : lapseOf(d);
  });

  protected readonly facts = computed<ValueItem[]>(() => {
    const d = this.detail();
    if (d === null) return [];
    this.i18n.language();
    const t = (key: Parameters<I18n["t"]>[0]) => this.i18n.t(key);
    const none = t("document.fact.none");
    const departments = this.docDepts()
      .map((x) => this.deptLabel(x.name, x.system_slug))
      .join(", ");
    const lapse = this.lapse();
    return [
      { label: t("document.fact.departments"), value: departments || none },
      ...(d.book
        ? [{ label: t("document.fact.book"), value: `${d.book.title}, ${d.book.edition}` }]
        : []),
      { label: t("document.fact.author"), value: d.created_by_name ?? none },
      { label: t("document.fact.created"), value: this.i18n.dateTime(d.created_at) },
      { label: t("document.fact.updated"), value: this.i18n.dateTime(d.updated_at) },
      ...(d.valid_from == null
        ? []
        : [{ label: t("document.fact.validFrom"), value: this.i18n.date(d.valid_from) }]),
      {
        label: t("document.fact.validUntil"),
        value: d.valid_until == null ? t("document.fact.unlimited") : this.i18n.date(d.valid_until),
      },
      ...(lapse === null || lapse.kind !== "invalid"
        ? []
        : [
            {
              label: t("document.fact.invalidated"),
              value: lapse.since === null ? none : this.i18n.date(lapse.since),
            },
          ]),
      ...(d.rejected
        ? [{ label: t("document.fact.rejected"), value: d.rejected_reason ?? none }]
        : []),
      { label: t("document.fact.version"), value: String(this.currentNumber()) },
      { label: t("document.fact.passages"), value: String(d.chunk_count) },
    ];
  });

  /** Why the draft cannot be saved yet, found before asking the server. */
  private readonly problem = signal<DraftProblem | null>(null);
  protected readonly problemText = computed(() => {
    const p = this.problem();
    if (p === null) return null;
    this.i18n.language();
    if (p.kind === "emptyPassage")
      return this.i18n.t("document.edit.emptyPassage", { number: p.number });
    if (p.kind === "emptyTitle") return this.i18n.t("document.edit.emptyTitle");
    return this.i18n.t("error.no_content_to_store");
  });
  protected readonly editError = computed(() => this.problemText() ?? this.saveError());

  protected readonly canApprove = computed(() => {
    const d = this.detail();
    return d !== null && !d.approved && d.permissions.approve;
  });
  protected readonly canReject = computed(() => {
    const d = this.detail();
    return d !== null && !d.approved && !d.rejected && d.permissions.reject;
  });

  constructor() {
    effect(() => {
      this.id();
      untracked(() => {
        this.detail.set(null);
        this.draft.set(null);
        void this.reloadDetail();
        void this.reloadDepts();
        void this.reloadVersions();
      });
    });
    void this.knowledge
      .departments()
      .then((list) => this.departments.set(list))
      .catch(() => undefined);
    effect(() => {
      const d = this.detail();
      document.title = d === null ? "knowledge" : `${d.title} · knowledge`;
    });
  }

  protected deptLabel(name: string, systemSlug: string): string {
    if (systemSlug === "public") return this.i18n.t("knowledge.department.public");
    if (systemSlug === "orphan") return this.i18n.t("knowledge.department.unassigned");
    return name;
  }

  // Each reload remembers which document it asked for and drops its answer when
  // the page has moved on to another one meanwhile (a relation link followed
  // before the slower answer came back), so one document never shows another's
  // detail or versions.
  protected async reloadDetail(): Promise<void> {
    const id = this.id();
    try {
      const detail = await this.knowledge.document(id);
      if (id !== this.id()) return;
      this.detail.set(detail);
      this.loadError.set(null);
    } catch (e) {
      if (id !== this.id()) return;
      this.detail.set(null);
      this.loadError.set(this.i18n.error(e));
    }
  }

  protected async reloadDepts(): Promise<void> {
    const id = this.id();
    try {
      const depts = await this.knowledge.documentDepartments(id);
      if (id === this.id()) this.docDepts.set(depts);
    } catch {
      if (id === this.id()) this.docDepts.set([]);
    }
  }

  protected async reloadVersions(): Promise<void> {
    const id = this.id();
    try {
      const versions = await this.api.versions(id);
      if (id === this.id()) this.versions.set(versions);
    } catch {
      if (id === this.id()) this.versions.set([]);
    }
  }

  protected reloadAfterVersionChange(): void {
    void this.reloadDetail();
    void this.reloadVersions();
  }

  protected selectTab(value: string | undefined): void {
    const known = DOCUMENT_TABS.find((t) => t === value);
    if (known === undefined || known === this.selectedTab()) return;
    void this.router.navigate(["/documents", this.id(), known], { replaceUrl: true });
  }

  protected tabLabel(value: DocumentTab): string {
    const d = this.detail();
    switch (value) {
      case "text":
        return this.i18n.t("document.tab.text");
      case "passages":
        return `${this.i18n.t("document.tab.passages")} · ${d?.chunk_count ?? 0}`;
      case "attachments":
        return this.i18n.t("document.tab.attachments");
      case "versions":
        return `${this.i18n.t("document.tab.versions")} · ${this.versions().length}`;
      case "relations":
        return this.i18n.t("document.tab.relations");
    }
  }

  protected startEdit(): void {
    const d = this.detail();
    if (d === null) return;
    this.saveError.set(null);
    this.problem.set(null);
    this.draft.set(draftFrom(d));
  }

  protected async approve(): Promise<void> {
    const d = this.detail();
    if (d === null) return;
    this.approving.set(true);
    try {
      await this.api.approve(d.document_id);
      this.notifications.show({
        status: "positive",
        title: this.i18n.t("knowledge.toast.approved"),
      });
      await this.reloadDetail();
    } catch (e) {
      this.notifications.show({ status: "negative", title: this.i18n.error(e) });
    } finally {
      this.approving.set(false);
    }
  }

  protected rejected(): void {
    this.notifications.show({ status: "positive", title: this.i18n.t("knowledge.toast.rejected") });
    void this.reloadDetail();
  }

  protected validityChanged(): void {
    void this.reloadDetail();
  }

  protected async save(): Promise<void> {
    const draft = this.draft();
    const d = this.detail();
    if (draft === null || d === null) return;
    const outcome = updateFrom(draft, d.content_type ?? "");
    if ("problem" in outcome) {
      this.problem.set(outcome.problem);
      this.saveError.set(null);
      return;
    }
    this.problem.set(null);
    this.saving.set(true);
    this.saveError.set(null);
    try {
      await this.api.update(d.document_id, outcome.update);
      this.notifications.show({ status: "positive", title: this.i18n.t("document.edit.saved") });
      this.draft.set(null);
      await Promise.all([this.reloadDetail(), this.reloadVersions()]);
    } catch (e) {
      this.saveError.set(this.i18n.error(e));
    } finally {
      this.saving.set(false);
    }
  }

  protected readonly deleteDocument = async (): Promise<void> => {
    const d = this.detail();
    if (d === null) return;
    await this.api.delete(d.document_id);
    this.notifications.show({ status: "positive", title: this.i18n.t("document.delete.done") });
    await this.router.navigateByUrl("/search");
  };

  protected readonly deleteMessage = computed(() =>
    this.i18n.t("document.delete.message", { title: this.detail()?.title ?? "" }),
  );
}
