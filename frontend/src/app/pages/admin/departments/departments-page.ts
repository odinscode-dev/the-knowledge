import { ChangeDetectionStrategy, Component, computed, inject, signal } from "@angular/core";
import {
  Alert,
  Badge,
  Button,
  DataGrid,
  DataGridCellTemplate,
  type DataGridColumn,
  Notifications,
  Page,
  PageActions,
} from "@odinscode/carbide-ng-core";
import { Session } from "../../../api/session";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import { ConfirmDialog } from "../../../shared/confirm-dialog";
import { type Department, type Group, KnowledgeApi } from "../../knowledge/api";
import { EntityFormDialog } from "../entity-form-dialog";
import { DepartmentDetailDialog } from "./department-detail-dialog";

/**
 * Departments: the project and topic categories documents are filed under, and, through the
 * groups attached to them, the visibility axis. A row opens
 * the department's access (or, for the reserved “Unassigned” one, the documents awaiting a
 * department).
 */
@Component({
  selector: "app-departments",
  imports: [
    Alert,
    Badge,
    Button,
    ConfirmDialog,
    DataGrid,
    DataGridCellTemplate,
    DepartmentDetailDialog,
    EntityFormDialog,
    Page,
    PageActions,
    TranslatePipe,
  ],
  templateUrl: "./departments-page.html",
  styleUrl: "./departments-page.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DepartmentsPage {
  private readonly api = inject(KnowledgeApi);
  private readonly notifications = inject(Notifications);
  private readonly session = inject(Session);
  protected readonly i18n = inject(I18n);

  protected readonly departments = signal<readonly Department[]>([]);
  protected readonly groups = signal<readonly Group[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal<string | null>(null);

  protected readonly createOpen = signal(false);
  protected readonly editing = signal<Department | null>(null);
  protected readonly editOpen = signal(false);
  protected readonly deleting = signal<Department | null>(null);
  protected readonly deleteOpen = signal(false);
  protected readonly detailFor = signal<Department | null>(null);
  protected readonly detailOpen = signal(false);

  /** Admin and supervisor manage access and approve; a user1 proposes departments. */
  protected readonly canManageAccess = this.session.canApprove;
  protected readonly rowId = (d: Department): string => d.id;

  /** The reserved departments (Public, Unassigned) first, then the rest by name. */
  protected readonly ordered = computed(() => {
    const all = this.departments();
    return [...all.filter((d) => d.system_slug !== ""), ...all.filter((d) => d.system_slug === "")];
  });

  protected display(d: Department): string {
    if (d.system_slug === "public") return this.i18n.t("knowledge.department.public");
    if (d.system_slug === "orphan") return this.i18n.t("knowledge.department.unassigned");
    return d.name;
  }

  protected readonly columns = computed<readonly DataGridColumn<Department>[]>(() => {
    this.i18n.language();
    return [
      {
        id: "name",
        header: this.i18n.t("admin.departments.name"),
        value: (d) => this.display(d),
        sortable: false,
      },
      {
        id: "description",
        header: this.i18n.t("admin.departments.description"),
        value: (d) => d.description,
        sortable: false,
      },
      {
        id: "documents",
        header: this.i18n.t("admin.departments.col.documents"),
        value: (d) => d.document_count,
        type: "number",
        sortable: false,
        width: "8rem",
      },
      {
        id: "groups",
        header: this.i18n.t("admin.departments.col.groups"),
        value: (d) => (d.system_slug === "" ? d.group_count : ""),
        type: "number",
        sortable: false,
        width: "8rem",
      },
      { id: "actions", header: "", value: () => "", sortable: false, width: "30rem" },
    ];
  });

  protected readonly deleteMessage = computed(() => {
    const d = this.deleting();
    return d === null
      ? ""
      : this.i18n.t("admin.departments.deleteMessage", { name: d.name, count: d.document_count });
  });
  protected readonly editInitial = computed(() => ({
    name: this.editing()?.name ?? "",
    description: this.editing()?.description ?? "",
  }));

  constructor() {
    void this.reload();
  }

  protected async reload(): Promise<void> {
    try {
      const [departments, groups] = await Promise.all([
        this.api.departments(),
        this.api.writableGroups().catch(() => []),
      ]);
      this.departments.set(departments);
      this.groups.set(groups);
      this.error.set(null);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.loading.set(false);
    }
  }

  protected detail(d: Department): void {
    this.detailFor.set(d);
    this.detailOpen.set(true);
  }

  protected edit(d: Department): void {
    this.editing.set(d);
    this.editOpen.set(true);
  }

  protected askDelete(d: Department): void {
    this.deleting.set(d);
    this.deleteOpen.set(true);
  }

  protected async approve(d: Department): Promise<void> {
    try {
      await this.api.updateDepartment(d.id, { approve: true });
      this.notifications.show({
        status: "positive",
        title: this.i18n.t("admin.departments.toast.approved"),
      });
      await this.reload();
    } catch (e) {
      this.notifications.show({ status: "negative", title: this.i18n.error(e) });
    }
  }

  protected readonly create = async (name: string, description: string): Promise<void> => {
    await this.api.createDepartment(name, description);
    await this.reload();
  };

  protected readonly update = async (name: string, description: string): Promise<void> => {
    const d = this.editing();
    if (d === null) return;
    await this.api.updateDepartment(d.id, { name, description });
    await this.reload();
  };

  protected readonly remove = async (): Promise<void> => {
    const d = this.deleting();
    if (d === null) return;
    await this.api.deleteDepartment(d.id);
    await this.reload();
  };
}
