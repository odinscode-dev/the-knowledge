import {
  ChangeDetectionStrategy,
  Component,
  computed,
  DestroyRef,
  effect,
  inject,
  signal,
  untracked,
} from "@angular/core";
import { toSignal } from "@angular/core/rxjs-interop";
import { ActivatedRoute, Router } from "@angular/router";
import {
  Alert,
  Badge,
  Button,
  Checkbox,
  Choice,
  DataGrid,
  DataGridCellTemplate,
  type DataGridColumn,
  type DataGridSorting,
  FormField,
  Input,
  Notifications,
  Page,
  PageActions,
  PageFilters,
  Popover,
  PopoverTrigger,
  Select,
} from "@odinscode/carbide-ng-core";
import { Session } from "../../api/session";
import { I18n, TranslatePipe } from "../../i18n/i18n";
import type { MessageKey } from "../../i18n/translate";
import { pagesLabel } from "../../shared/pages";
import {
  type Department,
  type DocumentListRow,
  KnowledgeApi,
  type SearchHistoryEntry,
  type UploadResult,
} from "./api";
import { departmentNamed } from "./departmentNamed";
import { departmentScope, sameScope, selectedDepartments } from "./departmentScope";
import {
  ATTACHMENTS_VALUES,
  type AttachmentsFilter,
  EXPIRING_DAYS,
  NO_FILTER,
  STATUS_VALUES,
  type StatusFilter,
  VALIDITY_VALUES,
  type ValidityFilter,
} from "./documentFilter";
import { fromSorting, toSorting } from "./documentSort";
import { lapseOf } from "./lapse";
import { stateBadges } from "./state";
import { groupByDocument, type KnowledgeDoc, type SearchResult } from "./types";
import { UploadDialog } from "./upload-dialog";
import { type KnowledgeView, viewFromParams, viewToParams } from "./view";

/** How many chunks to ask for per search; they group into fewer documents. */
const SEARCH_LIMIT = 30;
/** Below this length neither search arm carries a signal. */
const MIN_QUERY_LENGTH = 3;
/** Rows per page of the browse table. */
const BROWSE_PAGE = 100;
const TYPING_PAUSE_MS = 300;
const SEARCH_PAUSE_MS = 200;
const SNIPPET_LENGTH = 220;

function snippet(text: string): string {
  const flat = text.replace(/\s+/g, " ").trim();
  return flat.length <= SNIPPET_LENGTH ? flat : `${flat.slice(0, SNIPPET_LENGTH).trimEnd()}…`;
}

/**
 * The knowledge page as a list report: filter bar and one list. With
 * a search term the list is the search result, the best passages grouped by document; without
 * one it is the whole scope, browsed page by page in a sortable table (the search can never list
 * a department completely, the table always does). A term that names a department exactly offers
 * to open that department instead of guessing. Row-level security decides silently what either
 * list may contain.
 */
@Component({
  selector: "app-knowledge",
  imports: [
    Alert,
    Badge,
    Button,
    Checkbox,
    Choice,
    DataGrid,
    DataGridCellTemplate,
    FormField,
    Input,
    Page,
    PageActions,
    PageFilters,
    Popover,
    PopoverTrigger,
    Select,
    TranslatePipe,
    UploadDialog,
  ],
  templateUrl: "./knowledge.html",
  styleUrl: "./knowledge.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class KnowledgePage {
  private readonly api = inject(KnowledgeApi);
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  protected readonly i18n = inject(I18n);
  protected readonly session = inject(Session);
  private readonly notifications = inject(Notifications);

  private readonly params = toSignal(this.route.queryParamMap, { requireSync: true });
  protected readonly view = computed(() => viewFromParams(this.params()));

  /** What is typed in the search field; the address follows a moment after the last key. */
  protected readonly typed = signal(this.view().query);

  protected readonly departments = signal<readonly Department[]>([]);
  private readonly departmentsLoaded = signal(false);

  protected readonly searchResults = signal<readonly SearchResult[]>([]);
  protected readonly truncated = signal(false);
  protected readonly searching = computed(
    () => this.view().query.trim().length >= MIN_QUERY_LENGTH,
  );
  protected readonly searchLoading = signal(false);
  protected readonly searchError = signal<string | null>(null);
  protected readonly searchMs = signal<number | null>(null);
  protected readonly history = signal<readonly SearchHistoryEntry[]>([]);

  protected readonly rows = signal<readonly DocumentListRow[]>([]);
  protected readonly total = signal(0);
  private readonly nextCursor = signal("");
  protected readonly browseLoading = signal(false);
  protected readonly loadingMore = signal(false);
  protected readonly browseError = signal<string | null>(null);

  protected readonly statusValues = STATUS_VALUES;
  protected readonly validityValues = VALIDITY_VALUES;
  protected readonly attachmentsValues = ATTACHMENTS_VALUES;
  protected readonly locale = this.i18n.locale;

  /** The current browse list; a page asked for under an older number is dropped. */
  private requestId = 0;
  /**
   * The current search state. It moves on the moment the search text, departments or filters
   * change, not only when the delayed request starts: an answer for the state before is then
   * already stale and never shown.
   */
  private searchId = 0;
  private searchAbort: AbortController | null = null;

  /**
   * The ids ticked in the department filter: all of them until the person changes that. Ids
   * from the address are cleaned up first: duplicates and unknown departments do not count.
   */
  protected readonly selectedDeptIds = computed(() =>
    selectedDepartments(this.departments(), this.view().deptIds),
  );
  /**
   * No scoping (`undefined`) when exactly every department is ticked, the fast default. A proper
   * subset scopes to those ids; a deliberately emptied set stays `[]`, so both lists show nothing.
   * Equal content counts as unchanged, so an unrelated address change does not search again.
   */
  protected readonly deptFilter = computed(
    () => departmentScope(this.departments(), this.view().deptIds),
    { equal: sameScope },
  );
  protected readonly nothingSelected = computed(() => {
    const scope = this.deptFilter();
    return scope !== undefined && scope.length === 0;
  });
  protected readonly deptSummary = computed(() => {
    const all = this.departments();
    const selected = this.selectedDeptIds().length;
    return selected === all.length
      ? this.i18n.t("knowledge.departments.all")
      : this.i18n.t("knowledge.departments.some", { selected, total: all.length });
  });

  protected readonly docs = computed<KnowledgeDoc[]>(() => groupByDocument(this.searchResults()));
  protected readonly namedDept = computed(() =>
    this.searching()
      ? departmentNamed(this.view().query, this.departments(), (d) => this.deptLabel(d))
      : null,
  );
  protected readonly activeFilters = computed(() => {
    const f = this.view().filter;
    return [
      ...(f.status === "" ? [] : [this.statusLabel(f.status)]),
      ...(f.validity === "" ? [] : [this.validityLabel(f.validity)]),
      ...(f.attachments === "" ? [] : [this.attachmentsLabel(f.attachments)]),
    ];
  });
  protected readonly sorting = computed(() => {
    const { sort, order } = this.view().sort;
    return toSorting(sort, order);
  });
  protected readonly canApprove = this.session.canApprove;
  protected readonly uploadOpen = signal(false);
  /** Where a document can be filed: the real departments and Public, never the orphan bucket. */
  protected readonly fileable = computed(() =>
    this.departments().filter((d) => d.system_slug !== "orphan"),
  );

  protected readonly hitId = (doc: KnowledgeDoc): string => doc.documentId;
  protected readonly listId = (row: DocumentListRow): string => row.document_id;

  constructor() {
    void this.api
      .departments()
      .then((list) => this.departments.set(list))
      // The filter just stays empty; search and browse still work unscoped.
      .catch(() => undefined)
      .finally(() => this.departmentsLoaded.set(true));
    void this.loadHistory();

    // The address changed from outside (back, forward, a followed link): the field follows.
    effect(() => {
      const query = this.view().query;
      untracked(() => {
        if (query !== this.typed()) this.typed.set(query);
      });
    });

    // The address follows what is typed, a moment after the last key: one entry per search.
    effect((onCleanup) => {
      const typed = this.typed();
      if (typed === untracked(() => this.view().query)) return;
      const timer = setTimeout(() => this.change({ query: typed }), TYPING_PAUSE_MS);
      onCleanup(() => clearTimeout(timer));
    });

    // The search runs with a short pause so it does not fire on every key. Any change of the
    // search state first drops (and cancels) whatever answer is still on its way.
    effect((onCleanup) => {
      const searching = this.searching();
      const query = this.view().query.trim();
      const scope = this.deptFilter();
      const filter = this.view().filter;
      if (!searching) {
        untracked(() => this.clearSearch());
        return;
      }
      const id = untracked(() => {
        this.searchLoading.set(true);
        return this.invalidateSearch();
      });
      const timer = setTimeout(
        () => void this.runSearch(id, query, scope, filter),
        SEARCH_PAUSE_MS,
      );
      onCleanup(() => clearTimeout(timer));
    });
    inject(DestroyRef).onDestroy(() => this.invalidateSearch());

    // Browse whenever there is no search term, once the departments are known so the first
    // request already carries the right scope.
    effect(() => {
      const searching = this.searching();
      const loaded = this.departmentsLoaded();
      this.deptFilter();
      this.view();
      if (searching || !loaded) return;
      untracked(() => void this.loadFirstPage());
    });
  }

  /** Moves the address to the view with these changes, replacing the entry. */
  protected change(patch: Partial<KnowledgeView>): void {
    const next = { ...this.view(), ...patch };
    void this.router.navigate([], {
      relativeTo: this.route,
      queryParams: viewToParams(next),
      replaceUrl: true,
    });
  }

  protected setDepartments(ids: readonly string[]): void {
    this.change({ deptIds: ids });
  }

  protected toggleDepartment(id: string, on: boolean): void {
    const current = this.selectedDeptIds();
    this.setDepartments(on ? [...current, id] : current.filter((d) => d !== id));
  }

  protected selectAllDepartments(): void {
    this.setDepartments(this.departments().map((d) => d.id));
  }

  protected openDepartment(department: Department): void {
    this.change({ deptIds: [department.id], query: "" });
  }

  protected setFilter(key: "status" | "validity" | "attachments", event: Event): void {
    const target = event.target;
    if (!(target instanceof HTMLSelectElement)) return;
    const filter = { ...this.view().filter };
    if (key === "status") filter.status = STATUS_VALUES.find((v) => v === target.value) ?? "";
    if (key === "validity") filter.validity = VALIDITY_VALUES.find((v) => v === target.value) ?? "";
    if (key === "attachments") {
      filter.attachments = ATTACHMENTS_VALUES.find((v) => v === target.value) ?? "";
    }
    this.change({ filter });
  }

  protected resetFilters(): void {
    this.change({ filter: NO_FILTER });
  }

  protected typedText(event: Event): void {
    if (event.target instanceof HTMLInputElement) this.typed.set(event.target.value);
  }

  protected useHistory(query: string): void {
    this.typed.set(query);
    this.change({ query });
  }

  protected sortChanged(sorting: DataGridSorting): void {
    this.change({ sort: fromSorting(sorting) });
  }

  protected open(documentId: string): void {
    void this.router.navigate(["/documents", documentId]);
  }

  protected uploaded(result: UploadResult): void {
    this.notifications.show({
      status: "positive",
      title:
        result.chunks > 0
          ? this.i18n.t("knowledge.toast.uploaded", { count: result.chunks })
          : this.i18n.t("knowledge.toast.uploadedNotIndexed"),
    });
    if (!this.searching()) void this.loadFirstPage();
  }

  protected checked(event: Event): boolean {
    return event.target instanceof HTMLInputElement && event.target.checked;
  }

  // The readable name of a department, the reserved ones included.
  protected deptLabel(d: Pick<Department, "name" | "system_slug">): string {
    if (d.system_slug === "public") return this.i18n.t("knowledge.department.public");
    if (d.system_slug === "orphan") return this.i18n.t("knowledge.department.unassigned");
    return d.name;
  }

  protected deptLabelWide(d: Department): string {
    return d.system_slug === "public"
      ? this.i18n.t("knowledge.department.publicEveryone")
      : this.deptLabel(d);
  }

  private deptLabelById(id: string, name: string): string {
    const known = this.departments().find((d) => d.id === id);
    return known === undefined ? name : this.deptLabel(known);
  }

  protected statusLabel(value: StatusFilter): string {
    const keys: Record<StatusFilter, MessageKey> = {
      "": "knowledge.filter.all",
      approved: "knowledge.filter.status.approved",
      pending: "knowledge.filter.status.pending",
      rejected: "knowledge.filter.status.rejected",
    };
    return this.i18n.t(keys[value]);
  }

  protected validityLabel(value: ValidityFilter): string {
    const keys: Record<ValidityFilter, MessageKey> = {
      "": "knowledge.filter.all",
      current: "knowledge.filter.validity.current",
      expiring: "knowledge.filter.validity.expiring",
      lapsed: "knowledge.filter.validity.lapsed",
      expired: "knowledge.filter.validity.expired",
      invalid: "knowledge.filter.validity.invalid",
    };
    return this.i18n.t(keys[value], { days: EXPIRING_DAYS });
  }

  protected attachmentsLabel(value: AttachmentsFilter): string {
    const keys: Record<AttachmentsFilter, MessageKey> = {
      "": "knowledge.filter.all",
      with: "knowledge.filter.attachments.with",
      without: "knowledge.filter.attachments.without",
    };
    return this.i18n.t(keys[value]);
  }

  protected badges = stateBadges;

  protected lapseLine(row: DocumentListRow): string {
    const lapse = lapseOf(row);
    if (lapse === null) return "";
    const when =
      lapse.since === null ? this.i18n.t("knowledge.lapse.unknown") : this.i18n.date(lapse.since);
    const kind = this.i18n.t(
      lapse.kind === "invalid" ? "knowledge.lapse.invalid" : "knowledge.lapse.expired",
    );
    const reason =
      lapse.reason === null
        ? null
        : this.i18n.t("knowledge.lapse.reason", { reason: lapse.reason });
    return [when, kind, reason].filter((part) => part !== null).join(" · ");
  }

  protected readonly showLapse = computed(() =>
    ["lapsed", "expired", "invalid"].includes(this.view().filter.validity),
  );

  protected readonly browseColumns = computed<readonly DataGridColumn<DocumentListRow>[]>(() => {
    this.i18n.language();
    this.departments();
    return [
      { id: "title", header: this.i18n.t("knowledge.table.title"), value: (r) => r.title },
      {
        id: "departments",
        header: this.i18n.t("knowledge.table.departments"),
        value: (r) => r.departments.map((d) => this.deptLabelById(d.id, d.name)).join(", "),
        sortable: false,
        width: "16rem",
      },
      {
        id: "status",
        header: this.i18n.t("knowledge.table.status"),
        value: (r) =>
          stateBadges(r)
            .map((b) => this.i18n.t(b.label))
            .join(", "),
        sortable: false,
        width: "12rem",
      },
      ...(this.showLapse()
        ? [
            {
              id: "lapse",
              header: this.i18n.t("knowledge.table.lapse"),
              value: (r: DocumentListRow) => this.lapseLine(r),
              sortable: false,
            },
          ]
        : []),
      {
        id: "updated",
        header: this.i18n.t("knowledge.table.updated"),
        value: (r) => this.i18n.date(r.updated_at),
        width: "10rem",
      },
      {
        id: "created",
        header: this.i18n.t("knowledge.table.created"),
        value: (r) => this.i18n.date(r.created_at),
        width: "10rem",
      },
    ];
  });

  protected readonly searchColumns = computed<readonly DataGridColumn<KnowledgeDoc>[]>(() => {
    this.i18n.language();
    return [
      {
        id: "title",
        header: this.i18n.t("knowledge.table.title"),
        value: (d) => d.title,
        sortable: false,
        width: "22rem",
      },
      {
        id: "passage",
        header: this.i18n.t("knowledge.table.passage"),
        value: (d) => snippet(d.passages[0]?.content ?? ""),
        sortable: false,
      },
      {
        id: "status",
        header: this.i18n.t("knowledge.table.status"),
        value: (d) =>
          stateBadges(d)
            .map((b) => this.i18n.t(b.label))
            .join(", "),
        sortable: false,
        width: "12rem",
      },
    ];
  });

  /** Book and pages of a hit, "" when neither is known. */
  protected sourceOf(hit: SearchResult | undefined): string {
    const src = hit?.source;
    if (!src) return "";
    const pages = pagesLabel(this.i18n, src.page_from, src.page_to);
    return [src.book, pages].filter(Boolean).join(", ");
  }

  protected passageCount(doc: KnowledgeDoc): string {
    return this.i18n.t("knowledge.passageCount", { count: doc.passages.length });
  }

  /** Makes every search answer still on its way stale, cancels it, and returns the new number. */
  private invalidateSearch(): number {
    this.searchAbort?.abort();
    this.searchAbort = null;
    return ++this.searchId;
  }

  private clearSearch(): void {
    this.invalidateSearch();
    this.searchResults.set([]);
    this.truncated.set(false);
    this.searchError.set(null);
    this.searchLoading.set(false);
    this.searchMs.set(null);
  }

  private async runSearch(
    id: number,
    query: string,
    scope: readonly string[] | undefined,
    filter: KnowledgeView["filter"],
  ): Promise<void> {
    if (id !== this.searchId) return;
    const abort = new AbortController();
    this.searchAbort = abort;
    const startedAt = performance.now();
    try {
      const outcome = await this.api.search(query, SEARCH_LIMIT, scope, filter, abort.signal);
      if (id !== this.searchId) return;
      this.searchResults.set(outcome.results);
      this.truncated.set(outcome.truncated);
      this.searchError.set(null);
      // The round trip, not a server figure: what the person waited for.
      this.searchMs.set(performance.now() - startedAt);
      // The backend just recorded this search into the history; pick up the fresh list.
      void this.loadHistory();
    } catch (e) {
      if (id !== this.searchId) return;
      this.searchResults.set([]);
      this.truncated.set(false);
      this.searchError.set(this.i18n.error(e));
      this.searchMs.set(null);
    } finally {
      if (id === this.searchId) {
        this.searchLoading.set(false);
        this.searchAbort = null;
      }
    }
  }

  private async loadHistory(): Promise<void> {
    try {
      this.history.set(await this.api.searchHistory());
    } catch {
      // Best effort: the search box still works, the list is just empty.
    }
  }

  private async loadFirstPage(): Promise<void> {
    const id = ++this.requestId;
    const scope = this.deptFilter();
    if (scope !== undefined && scope.length === 0) {
      this.rows.set([]);
      this.total.set(0);
      this.nextCursor.set("");
      this.browseError.set(null);
      this.browseLoading.set(false);
      return;
    }
    this.browseLoading.set(true);
    try {
      const { sort, order } = this.view().sort;
      const page = await this.api.documentList({
        departments: scope ?? [],
        filter: this.view().filter,
        sort,
        order,
        limit: BROWSE_PAGE,
      });
      if (id !== this.requestId) return;
      this.rows.set(page.documents);
      this.total.set(page.total);
      this.nextCursor.set(page.next_cursor);
      this.browseError.set(null);
    } catch (e) {
      if (id !== this.requestId) return;
      this.rows.set([]);
      this.total.set(0);
      this.nextCursor.set("");
      this.browseError.set(this.i18n.error(e));
    } finally {
      if (id === this.requestId) this.browseLoading.set(false);
    }
  }

  protected readonly hasMore = computed(() => this.nextCursor() !== "");

  protected async loadMore(): Promise<void> {
    const after = this.nextCursor();
    if (after === "" || this.loadingMore()) return;
    this.loadingMore.set(true);
    // The page belongs to the list as it was when it was asked for. Once the sort,
    // filter or departments changed (loadFirstPage took a new requestId), it is
    // dropped instead of appended to the new list.
    const id = this.requestId;
    try {
      const { sort, order } = this.view().sort;
      const page = await this.api.documentList({
        departments: this.deptFilter() ?? [],
        filter: this.view().filter,
        sort,
        order,
        limit: BROWSE_PAGE,
        after,
      });
      if (id !== this.requestId) return;
      this.rows.update((prev) => [...prev, ...page.documents]);
      this.total.set(page.total);
      this.nextCursor.set(page.next_cursor);
    } catch (e) {
      if (id === this.requestId) this.browseError.set(this.i18n.error(e));
    } finally {
      this.loadingMore.set(false);
    }
  }
}
