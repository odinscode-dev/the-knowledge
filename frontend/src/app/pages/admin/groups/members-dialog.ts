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
import { Alert, Button, Modal, ModalFooter, Select } from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import type { Group } from "../../knowledge/api";
import { AdminApi } from "../api";
import { personName, roleTakesGroups } from "../roles";
import type { AdminUser, Membership } from "../schemas";

/**
 * Who belongs to a group. Membership is a plain grant, with no per-group role (migration 0007).
 * Rows are cross-referenced against the users list the page already has.
 */
@Component({
  selector: "app-members-dialog",
  imports: [Alert, Button, Modal, ModalFooter, Select, TranslatePipe],
  template: `
    <cng-modal [(open)]="open" [heading]="heading()" size="medium" [closeLabel]="'common.done' | t">
      @if (group(); as g) {
        @if (g.description !== "") {
          <p class="desc">{{ g.description }}</p>
        }
        @if (error(); as text) {
          <cng-alert status="negative">{{ text }}</cng-alert>
        }
        <div class="add">
          <select
            cngSelect
            [attr.aria-label]="'admin.members.user' | t"
            (change)="pick($event)"
          >
            <option value="" [selected]="toAdd() === ''">
              {{ (addable().length === 0 ? "admin.members.noneLeft" : "admin.members.addPlaceholder") | t }}
            </option>
            @for (u of addable(); track u.user_id) {
              <option [value]="u.user_id" [selected]="toAdd() === u.user_id">{{ name(u) }}</option>
            }
          </select>
          <button cngButton="primary" type="button" [disabled]="toAdd() === ''" (click)="add()">
            {{ "common.add" | t }}
          </button>
        </div>
        <ul class="members">
          @for (m of rows(); track m.id) {
            <li>
              <span class="who">{{ m.name }}</span>
              <span class="since">{{ i18n.date(m.since) }}</span>
              <button
                cngButton="ghost"
                type="button"
                [attr.aria-label]="'common.removeNamed' | t: { name: m.name }"
                (click)="remove(m.id)"
              >
                {{ "common.remove" | t }}
              </button>
            </li>
          } @empty {
            <li class="desc">{{ "admin.members.empty" | t }}</li>
          }
        </ul>
      }
      <ng-container cngModalFooter>
        <button cngButton="primary" type="button" (click)="open.set(false)">{{ "common.done" | t }}</button>
      </ng-container>
    </cng-modal>
  `,
  styles: `
    .desc {
      color: var(--cng-text-secondary);
    }
    .add {
      display: flex;
      gap: var(--cng-space-3);
      margin-block-end: var(--cng-space-4);
    }
    .add select {
      flex: 1;
    }
    .members {
      list-style: none;
      margin: 0;
      padding: 0;
      display: grid;
    }
    .members li {
      display: grid;
      grid-template-columns: 1fr auto auto;
      align-items: center;
      gap: var(--cng-space-3);
      padding-block: var(--cng-space-2);
      border-block-end: 1px solid var(--cng-border-subtle);
    }
    .since {
      color: var(--cng-text-secondary);
      font-size: var(--cng-fs-small);
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class MembersDialog {
  readonly open = model(false);
  readonly group = input<Group | null>(null);
  readonly memberships = input.required<readonly Membership[]>();
  readonly users = input.required<readonly AdminUser[]>();
  readonly changed = output<void>();

  private readonly api = inject(AdminApi);
  protected readonly i18n = inject(I18n);
  protected readonly toAdd = signal("");
  protected readonly error = signal<string | null>(null);

  protected readonly heading = computed(() =>
    this.i18n.t("admin.members.of", { name: this.group()?.name ?? "" }),
  );

  private readonly inGroup = computed(() => {
    const id = this.group()?.id;
    return this.memberships().filter((m) => m.group_id === id);
  });

  /**
   * Admin and supervisor already see every group whatever their membership, so an explicit
   * membership means nothing for them: never offered here, and the backend rejects it.
   */
  protected readonly addable = computed(() => {
    const members = new Set(this.inGroup().map((m) => m.user_id));
    return this.users().filter((u) => !members.has(u.user_id) && roleTakesGroups(u.role));
  });

  protected readonly rows = computed(() =>
    this.inGroup().map((m) => ({
      id: m.id,
      name: this.userName(m.user_id),
      since: m.created_at,
    })),
  );

  constructor() {
    effect(() => {
      if (!this.open()) return;
      untracked(() => {
        this.toAdd.set("");
        this.error.set(null);
      });
    });
  }

  private userName(userId: string): string {
    const user = this.users().find((u) => u.user_id === userId);
    return user === undefined ? userId : personName(user);
  }

  protected name(user: AdminUser): string {
    return personName(user);
  }

  protected pick(event: Event): void {
    if (event.target instanceof HTMLSelectElement) this.toAdd.set(event.target.value);
  }

  protected async add(): Promise<void> {
    const group = this.group();
    if (group === null || this.toAdd() === "") return;
    await this.run(async () => {
      await this.api.createMembership(this.toAdd(), group.id);
      this.toAdd.set("");
    });
  }

  protected remove(membershipId: string): Promise<void> {
    return this.run(() => this.api.deleteMembership(membershipId));
  }

  private async run(work: () => Promise<unknown>): Promise<void> {
    this.error.set(null);
    try {
      await work();
      this.changed.emit();
    } catch (e) {
      this.error.set(this.i18n.error(e));
    }
  }
}
