import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  inject,
  input,
  model,
  output,
  signal,
  untracked,
} from "@angular/core";
import {
  Alert,
  Button,
  Checkbox,
  Choice,
  FormField,
  Input,
  Modal,
  ModalFooter,
  PasswordField,
  Select,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import { isOneOf } from "../../../lib/guards";
import type { Group } from "../../knowledge/api";
import { AdminApi } from "../api";
import { ROLE_LABELS, roleTakesGroups, USER_ROLES, type UserRole } from "../roles";
import type { AdminUser } from "../schemas";

/**
 * Provisions a new person or edits one. A new account gets a login (a short name picked freely,
 * never an email address) and a first password, shown nowhere afterwards: there is no "forgot
 * password" flow, only an admin's reset. Someone who sees through groups needs at least one;
 * an admin or supervisor takes none. The backend enforces
 * both; this keeps the button honest and the picker out of the way.
 */
@Component({
  selector: "app-user-dialog",
  imports: [
    Alert,
    Button,
    Checkbox,
    Choice,
    FormField,
    Input,
    Modal,
    ModalFooter,
    PasswordField,
    Select,
    TranslatePipe,
  ],
  templateUrl: "./user-dialog.html",
  styleUrl: "./user-dialog.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class UserDialog {
  readonly open = model(false);
  /** The account to edit; without one the dialog creates a new one. */
  readonly user = input<AdminUser | null>(null);
  /** Every group the admin may assign. */
  readonly groups = input.required<readonly Group[]>();
  readonly saved = output<void>();

  private readonly api = inject(AdminApi);
  protected readonly i18n = inject(I18n);

  protected readonly login = signal("");
  protected readonly password = signal("");
  protected readonly firstName = signal("");
  protected readonly lastName = signal("");
  protected readonly role = signal<UserRole>("user2");
  protected readonly groupIds = signal<readonly string[]>([]);
  protected readonly busy = signal(false);
  protected readonly error = signal<string | null>(null);

  protected readonly roles = USER_ROLES;
  protected readonly creating = computed(() => this.user() === null);
  protected readonly takesGroups = computed(() => roleTakesGroups(this.role()));
  protected readonly heading = computed(() =>
    this.creating() ? this.i18n.t("admin.users.createTitle") : (this.user()?.login ?? ""),
  );
  protected readonly canSubmit = computed(
    () =>
      !this.busy() &&
      (!this.creating() || (this.login().trim() !== "" && this.password().length >= 8)) &&
      (!this.takesGroups() || this.groupIds().length > 0 || !this.creating()),
  );

  constructor() {
    // Every opening starts from the account, or empty.
    effect(() => {
      if (!this.open()) return;
      const user = this.user();
      untracked(() => {
        this.login.set("");
        this.password.set("");
        this.firstName.set(user?.first_name ?? "");
        this.lastName.set(user?.last_name ?? "");
        this.role.set(user?.role ?? "user2");
        this.groupIds.set(user?.group_ids ?? []);
        this.error.set(null);
      });
    });
  }

  protected roleLabel(role: UserRole): string {
    return this.i18n.t(ROLE_LABELS[role]);
  }

  protected text(event: Event): string {
    return event.target instanceof HTMLInputElement ? event.target.value : "";
  }

  protected pickRole(event: Event): void {
    if (event.target instanceof HTMLSelectElement && isOneOf(USER_ROLES, event.target.value)) {
      this.role.set(event.target.value);
    }
  }

  protected toggleGroup(id: string, event: Event): void {
    const on = event.target instanceof HTMLInputElement && event.target.checked;
    this.groupIds.update((ids) => (on ? [...ids, id] : ids.filter((g) => g !== id)));
  }

  protected close(open: boolean): void {
    if (!open && !this.busy()) this.open.set(false);
  }

  protected async submit(): Promise<void> {
    if (!this.canSubmit()) return;
    const first = this.firstName().trim();
    const last = this.lastName().trim();
    const groupIds = this.takesGroups() ? this.groupIds() : [];
    this.busy.set(true);
    this.error.set(null);
    try {
      const user = this.user();
      if (user === null) {
        await this.api.createUser({
          login: this.login().trim(),
          password: this.password(),
          displayName: `${first} ${last}`.trim(),
          firstName: first,
          lastName: last,
          role: this.role(),
          groupIds,
        });
      } else {
        await this.api.updateUser(user.user_id, {
          displayName: user.display_name,
          firstName: first,
          lastName: last,
          role: this.role(),
          groupIds,
        });
      }
      this.saved.emit();
      this.open.set(false);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.busy.set(false);
    }
  }
}
