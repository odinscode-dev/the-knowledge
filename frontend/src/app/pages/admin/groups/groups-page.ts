import { ChangeDetectionStrategy, Component, computed, inject, signal } from "@angular/core";
import {
  Alert,
  Button,
  DataGrid,
  DataGridCellTemplate,
  type DataGridColumn,
  Page,
  PageActions,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import { ConfirmDialog } from "../../../shared/confirm-dialog";
import { type Group, KnowledgeApi } from "../../knowledge/api";
import { AdminApi } from "../api";
import { EntityFormDialog } from "../entity-form-dialog";
import type { AdminUser, Membership } from "../schemas";
import { MembersDialog } from "./members-dialog";

/**
 * People groups: create, rename and delete them, and open one to see who belongs to it.
 * Departments have their own page.
 */
@Component({
  selector: "app-groups",
  imports: [
    Alert,
    Button,
    ConfirmDialog,
    DataGrid,
    DataGridCellTemplate,
    EntityFormDialog,
    MembersDialog,
    Page,
    PageActions,
    TranslatePipe,
  ],
  templateUrl: "./groups-page.html",
  styleUrl: "./groups-page.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class GroupsPage {
  private readonly admin = inject(AdminApi);
  private readonly knowledge = inject(KnowledgeApi);
  protected readonly i18n = inject(I18n);

  protected readonly groups = signal<readonly Group[]>([]);
  protected readonly memberships = signal<readonly Membership[]>([]);
  protected readonly users = signal<readonly AdminUser[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal<string | null>(null);

  protected readonly createOpen = signal(false);
  protected readonly editing = signal<Group | null>(null);
  protected readonly editOpen = signal(false);
  protected readonly deleting = signal<Group | null>(null);
  protected readonly deleteOpen = signal(false);
  protected readonly membersFor = signal<Group | null>(null);
  protected readonly membersOpen = signal(false);
  protected readonly rowId = (g: Group): string => g.id;

  protected readonly columns = computed<readonly DataGridColumn<Group>[]>(() => {
    this.i18n.language();
    return [
      {
        id: "name",
        header: this.i18n.t("admin.groups.name"),
        value: (g) => g.name,
        sortable: false,
      },
      {
        id: "description",
        header: this.i18n.t("admin.groups.description"),
        value: (g) => (g.description === "" ? "—" : g.description),
        sortable: false,
      },
      {
        id: "members",
        header: this.i18n.t("admin.groups.members"),
        value: (g) => g.member_count,
        type: "number",
        sortable: false,
        width: "8rem",
      },
      {
        id: "created",
        header: this.i18n.t("admin.groups.created"),
        value: (g) => this.day(g.created_at),
        sortable: false,
        width: "8rem",
      },
      {
        id: "updated",
        header: this.i18n.t("admin.groups.updated"),
        value: (g) => this.day(g.updated_at),
        sortable: false,
        width: "8rem",
      },
      { id: "actions", header: "", value: () => "", sortable: false, width: "24rem" },
    ];
  });

  protected readonly deleteMessage = computed(() => {
    const g = this.deleting();
    if (g === null) return "";
    return g.member_count > 0
      ? this.i18n.t("admin.groups.deleteWithMembers", { name: g.name, count: g.member_count })
      : this.i18n.t("admin.groups.deleteNoMembers", { name: g.name });
  });
  protected readonly editInitial = computed(() => ({
    name: this.editing()?.name ?? "",
    description: this.editing()?.description ?? "",
  }));
  protected readonly editHeading = computed(() =>
    this.i18n.t("common.editNamed", { name: this.editing()?.name ?? "" }),
  );

  constructor() {
    void this.reload();
  }

  private day(iso: string): string {
    return Number.isNaN(new Date(iso).getTime()) ? "" : this.i18n.date(iso);
  }

  protected async reload(): Promise<void> {
    try {
      // The writable set is every group for an admin: the same call the upload form makes.
      const [groups, memberships, users] = await Promise.all([
        this.knowledge.writableGroups(),
        this.admin.memberships().catch(() => []),
        this.admin.users().catch(() => []),
      ]);
      this.groups.set(groups);
      this.memberships.set(memberships);
      this.users.set(users);
      this.error.set(null);
      // A group that no longer exists cannot stay open.
      const open = this.membersFor();
      if (open !== null) this.membersFor.set(groups.find((g) => g.id === open.id) ?? null);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.loading.set(false);
    }
  }

  protected members(g: Group): void {
    this.membersFor.set(g);
    this.membersOpen.set(true);
  }

  protected edit(g: Group): void {
    this.editing.set(g);
    this.editOpen.set(true);
  }

  protected askDelete(g: Group): void {
    this.deleting.set(g);
    this.deleteOpen.set(true);
  }

  protected readonly create = async (name: string, description: string): Promise<void> => {
    await this.admin.createGroup(name, description);
    await this.reload();
  };

  protected readonly update = async (name: string, description: string): Promise<void> => {
    const g = this.editing();
    if (g === null) return;
    await this.admin.updateGroup(g.id, name, description);
    await this.reload();
  };

  protected readonly remove = async (): Promise<void> => {
    const g = this.deleting();
    if (g === null) return;
    await this.admin.deleteGroup(g.id);
    await this.reload();
  };
}
