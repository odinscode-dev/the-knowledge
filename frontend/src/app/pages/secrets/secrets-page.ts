import { ChangeDetectionStrategy, Component, computed, inject, signal } from "@angular/core";
import {
  Alert,
  Button,
  DataGrid,
  DataGridCellTemplate,
  type DataGridColumn,
  Notifications,
  Page,
  PageActions,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../i18n/i18n";
import { ConfirmDialog } from "../../shared/confirm-dialog";
import { type Secret, SecretsApi } from "./api";
import { SecretDialog } from "./secret-dialog";

/**
 * My secrets: access keys for other services that my agent uses through TK, inserted by
 * the server, only towards the hosts I allow. The value is never shown again after saving.
 */
@Component({
  selector: "app-secrets-page",
  imports: [
    Alert,
    Button,
    ConfirmDialog,
    DataGrid,
    DataGridCellTemplate,
    Page,
    PageActions,
    SecretDialog,
    TranslatePipe,
  ],
  template: `
    <cng-page fill [heading]="'secrets.title' | t">
      <button cngPageActions cngButton="primary" type="button" [disabled]="!available()" (click)="openNew()">
        {{ "secrets.new" | t }}
      </button>
      <p class="note">{{ "secrets.intro" | t }}</p>
      @if (!available()) {
        <cng-alert status="critical">{{ "secrets.unavailable" | t }}</cng-alert>
      }
      @if (error(); as text) {
        <cng-alert status="negative">{{ text }}</cng-alert>
      }
      <cng-data-grid
        class="grid"
        [label]="'secrets.title' | t"
        [columns]="columns()"
        [rows]="secrets()"
        [rowId]="rowId"
        [locale]="i18n.locale()"
        [loading]="loading()"
        [loadingText]="'common.loading' | t"
        [emptyText]="'secrets.empty' | t"
      >
        <ng-template cngDataGridCell="actions" [cngDataGridCellOf]="secrets()" let-row>
          <button
            cngButton="ghost"
            type="button"
            [attr.aria-label]="'common.editNamed' | t: { name: row.name }"
            (click)="openEdit(row)"
          >
            {{ "common.edit" | t }}
          </button>
          <button
            cngButton="ghost"
            type="button"
            [attr.aria-label]="'common.deleteNamed' | t: { name: row.name }"
            (click)="ask(row)"
          >
            {{ "common.delete" | t }}
          </button>
        </ng-template>
      </cng-data-grid>
    </cng-page>

    <app-secret-dialog [(open)]="dialogOpen" [secret]="editing()" (saved)="reload()" />
    <app-confirm-dialog
      [(open)]="confirmOpen"
      [heading]="'secrets.deleteTitle' | t"
      [message]="deleteMessage()"
      [confirmText]="'common.delete' | t"
      danger
      [action]="remove"
    />
  `,
  styles: `
    /* As on the token page: the page and its list fill the shell's height. */
    :host {
      display: contents;
    }

    .note {
      margin: 0;
      color: var(--cng-text-secondary);
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class SecretsPage {
  private readonly api = inject(SecretsApi);
  private readonly notifications = inject(Notifications);
  protected readonly i18n = inject(I18n);

  protected readonly secrets = signal<readonly Secret[]>([]);
  protected readonly available = signal(true);
  protected readonly loading = signal(true);
  protected readonly error = signal<string | null>(null);
  protected readonly dialogOpen = signal(false);
  protected readonly editing = signal<Secret | null>(null);
  protected readonly confirmOpen = signal(false);
  protected readonly deleting = signal<Secret | null>(null);
  protected readonly rowId = (s: Secret): string => s.id;

  protected readonly deleteMessage = computed(() =>
    this.i18n.t("secrets.deleteMessage", { name: this.deleting()?.name ?? "" }),
  );

  protected readonly columns = computed<readonly DataGridColumn<Secret>[]>(() => {
    this.i18n.language();
    return [
      { id: "name", header: this.i18n.t("secrets.name"), value: (s) => s.name, width: "12rem" },
      {
        id: "description",
        header: this.i18n.t("secrets.description"),
        value: (s) => s.description,
      },
      {
        id: "inject",
        header: this.i18n.t("secrets.inserted"),
        value: (s) =>
          s.inject_kind === "ssh"
            ? `SSH ${s.inject_name}@`
            : `${s.inject_kind === "header" ? `${s.inject_name}:` : `?${s.inject_name}=`} ${s.inject_format}`,
        width: "16rem",
      },
      {
        id: "hosts",
        header: this.i18n.t("secrets.hosts"),
        value: (s) => s.allowed_hosts.join(", "),
        width: "14rem",
      },
      {
        id: "used",
        header: this.i18n.t("secrets.lastUsed"),
        value: (s) => (s.last_used_at == null ? "—" : this.i18n.dateTime(s.last_used_at)),
        width: "11rem",
      },
      { id: "actions", header: "", value: () => "", sortable: false, width: "12rem" },
    ];
  });

  constructor() {
    void this.reload();
  }

  protected async reload(): Promise<void> {
    this.loading.set(true);
    try {
      const body = await this.api.list();
      this.secrets.set(body.secrets);
      this.available.set(body.available);
      this.error.set(null);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.loading.set(false);
    }
  }

  protected openNew(): void {
    this.editing.set(null);
    this.dialogOpen.set(true);
  }

  protected openEdit(secret: Secret): void {
    this.editing.set(secret);
    this.dialogOpen.set(true);
  }

  protected ask(secret: Secret): void {
    this.deleting.set(secret);
    this.confirmOpen.set(true);
  }

  protected readonly remove = async (): Promise<void> => {
    const s = this.deleting();
    if (s === null) return;
    await this.api.delete(s.id);
    this.notifications.show({ status: "positive", title: this.i18n.t("common.delete") });
    await this.reload();
  };
}
