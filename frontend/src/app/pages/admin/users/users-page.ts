import { ChangeDetectionStrategy, Component, computed, inject, signal } from "@angular/core";
import {
  Alert,
  Badge,
  Button,
  DataGrid,
  DataGridCellTemplate,
  type DataGridColumn,
  Page,
  PageActions,
  Select,
} from "@odinscode/carbide-ng-core";
import { Session } from "../../../api/session";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import { isOneOf } from "../../../lib/guards";
import { ConfirmDialog } from "../../../shared/confirm-dialog";
import { type Group, KnowledgeApi } from "../../knowledge/api";
import { AdminApi } from "../api";
import {
  personName,
  ROLE_LABELS,
  roleBadge,
  roleTakesGroups,
  USER_ROLES,
  type UserRole,
} from "../roles";
import type { AdminUser } from "../schemas";
import { ResetPasswordDialog } from "./reset-password-dialog";
import { UserDialog } from "./user-dialog";

/**
 * Every provisioned person: name, groups, role. Admin only; the menu offers this page to an
 * admin, and the backend enforces the same boundary independently.
 */
@Component({
  selector: "app-users",
  imports: [
    Alert,
    Badge,
    Button,
    ConfirmDialog,
    DataGrid,
    DataGridCellTemplate,
    Page,
    PageActions,
    ResetPasswordDialog,
    Select,
    TranslatePipe,
    UserDialog,
  ],
  templateUrl: "./users-page.html",
  styleUrl: "./users-page.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class UsersPage {
  private readonly admin = inject(AdminApi);
  private readonly knowledge = inject(KnowledgeApi);
  private readonly session = inject(Session);
  protected readonly i18n = inject(I18n);

  protected readonly users = signal<readonly AdminUser[]>([]);
  protected readonly groups = signal<readonly Group[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal<string | null>(null);

  protected readonly createOpen = signal(false);
  protected readonly editing = signal<AdminUser | null>(null);
  protected readonly editOpen = signal(false);
  protected readonly resetting = signal<AdminUser | null>(null);
  protected readonly resetOpen = signal(false);
  protected readonly deleting = signal<AdminUser | null>(null);
  protected readonly deleteOpen = signal(false);
  protected readonly roleChange = signal<{ user: AdminUser; role: UserRole } | null>(null);
  protected readonly roleOpen = signal(false);

  protected readonly roles = USER_ROLES;
  protected readonly rowId = (u: AdminUser): string => u.user_id;
  protected readonly badge = roleBadge;
  protected readonly displayName = personName;

  /** The signed-in admin's own role is shown but not offered for change. */
  protected readonly myId = computed(() => this.session.profile()?.user_id ?? "");

  protected readonly columns = computed<readonly DataGridColumn<AdminUser>[]>(() => {
    this.i18n.language();
    return [
      {
        id: "login",
        header: this.i18n.t("admin.users.login"),
        value: (u) => u.login,
        sortable: false,
        width: "8rem",
      },
      {
        id: "first",
        header: this.i18n.t("admin.users.firstName"),
        value: (u) => u.first_name,
        sortable: false,
        width: "8rem",
      },
      {
        id: "last",
        header: this.i18n.t("admin.users.lastName"),
        value: (u) => u.last_name,
        sortable: false,
        width: "8rem",
      },
      {
        id: "groups",
        header: this.i18n.t("admin.users.groups"),
        value: (u) => (u.group_names.length === 0 ? "—" : u.group_names.join(", ")),
        sortable: false,
      },
      {
        id: "role",
        header: this.i18n.t("admin.users.role"),
        value: (u) => this.roleLabel(u.role),
        sortable: false,
        width: "12rem",
      },
      { id: "actions", header: "", value: () => "", sortable: false, width: "24rem" },
    ];
  });

  protected readonly roleChangeMessage = computed(() => {
    const change = this.roleChange();
    if (change === null) return "";
    return this.i18n.t("admin.users.roleChangeMessage", {
      name: personName(change.user),
      from: this.roleLabel(change.user.role),
      to: this.roleLabel(change.role),
    });
  });
  protected readonly deleteMessage = computed(() => {
    const user = this.deleting();
    return this.i18n.t("admin.users.deleteMessage", {
      name: user === null ? "" : personName(user),
    });
  });

  constructor() {
    void this.reload();
    // The group picker lists every group the admin may assign; a failure just leaves it empty.
    void this.knowledge
      .writableGroups()
      .then((groups) => this.groups.set(groups))
      .catch(() => undefined);
  }

  protected roleLabel(role: string): string {
    return isOneOf(USER_ROLES, role) ? this.i18n.t(ROLE_LABELS[role]) : role;
  }

  protected async reload(): Promise<void> {
    this.loading.set(true);
    try {
      this.users.set(await this.admin.users());
      this.error.set(null);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.loading.set(false);
    }
  }

  protected pickRole(user: AdminUser, event: Event): void {
    const target = event.target;
    if (!(target instanceof HTMLSelectElement) || !isOneOf(USER_ROLES, target.value)) return;
    if (target.value === user.role) return;
    this.roleChange.set({ user, role: target.value });
    this.roleOpen.set(true);
    // The dialog decides; until then the list still shows the stored role.
    target.value = user.role;
  }

  protected edit(user: AdminUser): void {
    this.editing.set(user);
    this.editOpen.set(true);
  }

  protected resetFor(user: AdminUser): void {
    this.resetting.set(user);
    this.resetOpen.set(true);
  }

  protected askDelete(user: AdminUser): void {
    this.deleting.set(user);
    this.deleteOpen.set(true);
  }

  protected readonly changeRole = async (): Promise<void> => {
    const change = this.roleChange();
    if (change === null) return;
    const { user, role } = change;
    await this.admin.updateUser(user.user_id, {
      displayName: user.display_name,
      firstName: user.first_name,
      lastName: user.last_name,
      role,
      // An admin or supervisor takes no group; the empty list also clears the groups of
      // someone promoted.
      groupIds: roleTakesGroups(role) ? user.group_ids : [],
    });
    await this.reload();
  };

  protected readonly remove = async (): Promise<void> => {
    const user = this.deleting();
    if (user === null) return;
    await this.admin.deleteUser(user.user_id);
    await this.reload();
  };
}
