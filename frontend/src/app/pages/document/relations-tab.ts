import { NgTemplateOutlet } from "@angular/common";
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
import { RouterLink } from "@angular/router";
import {
  Alert,
  DataGrid,
  DataGridCellTemplate,
  type DataGridColumn,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../i18n/i18n";
import type { DocumentDetail } from "../knowledge/api";
import { DocumentApi, type DocumentRelation, type RelationEnd } from "./api";

/**
 * The document's place in the knowledge graph: the relations it states itself, and those other
 * documents state about it. A document at either end opens its own page.
 */
@Component({
  selector: "app-relations-tab",
  imports: [Alert, DataGrid, DataGridCellTemplate, NgTemplateOutlet, RouterLink, TranslatePipe],
  templateUrl: "./relations-tab.html",
  styleUrl: "./tab.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class RelationsTab {
  readonly detail = input.required<DocumentDetail>();

  private readonly api = inject(DocumentApi);
  protected readonly i18n = inject(I18n);

  protected readonly relations = signal<readonly DocumentRelation[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal<string | null>(null);

  protected readonly own = computed(() =>
    this.relations().filter((r) => r.document_id === this.detail().document_id),
  );
  protected readonly incoming = computed(() =>
    this.relations().filter((r) => r.document_id !== this.detail().document_id),
  );

  protected readonly rowId = (r: DocumentRelation): string =>
    `${r.document_id}|${r.from.name}|${r.type}|${r.to.name}|${r.from.type}|${r.to.type}`;

  private readonly base = computed<DataGridColumn<DocumentRelation>[]>(() => {
    this.i18n.language();
    return [
      { id: "from", header: this.i18n.t("document.relations.from"), value: (r) => r.from.name },
      { id: "type", header: this.i18n.t("document.relations.type"), value: (r) => r.type },
      { id: "to", header: this.i18n.t("document.relations.to"), value: (r) => r.to.name },
    ];
  });
  protected readonly ownColumns = this.base;
  protected readonly incomingColumns = computed<DataGridColumn<DocumentRelation>[]>(() => [
    {
      id: "source",
      header: this.i18n.t("document.relations.source"),
      value: (r) => r.document_title,
    },
    ...this.base(),
  ]);

  constructor() {
    effect(() => {
      this.detail().document_id;
      untracked(() => void this.load());
    });
  }

  /** The document an end names, when it is another one than this page's. */
  protected link(end: RelationEnd): string | null {
    return end.document_id !== undefined && end.document_id !== this.detail().document_id
      ? end.document_id
      : null;
  }

  protected isSelf(end: RelationEnd): boolean {
    return end.document_id === this.detail().document_id;
  }

  private async load(): Promise<void> {
    this.loading.set(true);
    try {
      this.relations.set(await this.api.relations(this.detail().document_id));
      this.error.set(null);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.loading.set(false);
    }
  }
}
