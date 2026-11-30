import { ChangeDetectionStrategy, Component, computed, inject, signal } from "@angular/core";
import {
  Alert,
  Badge,
  type BadgeStatus,
  Button,
  DataGrid,
  DataGridCellTemplate,
  type DataGridColumn,
  Notifications,
  Page,
  PageActions,
} from "@odinscode/carbide-ng-core";
import { Session } from "../../api/session";
import { I18n, TranslatePipe } from "../../i18n/i18n";
import type { MessageKey } from "../../i18n/translate";
import { ConfirmDialog } from "../../shared/confirm-dialog";
import { type TokenSummary, TokensApi } from "./api";
import { CreateTokenDialog } from "./create-token-dialog";
import { EditScopesDialog } from "./edit-scopes-dialog";

type TokenStatus = "active" | "revoked" | "expired";

function statusOf(token: TokenSummary): TokenStatus {
  if (token.revoked_at != null) return "revoked";
  if (token.expires_at != null && new Date(token.expires_at).getTime() < Date.now())
    return "expired";
  return "active";
}

const STATUS_BADGE: Record<TokenStatus, BadgeStatus> = {
  active: "positive",
  expired: "critical",
  revoked: "negative",
};

const STATUS_LABEL: Record<TokenStatus, MessageKey> = {
  active: "admin.tokens.status.active",
  revoked: "admin.tokens.status.revoked",
  expired: "admin.tokens.status.expired",
};

/** A pending revoke or delete, confirmed before it runs. */
interface Pending {
  token: TokenSummary;
  kind: "revoke" | "delete";
}

/**
 * My own tokens: how an AI agent authenticates as me. Self-service: every signed-in person
 * reaches this page and manages only their own tokens (internal/httpapi/tokens.go).
 */
@Component({
  selector: "app-tokens",
  imports: [
    Alert,
    Badge,
    Button,
    ConfirmDialog,
    CreateTokenDialog,
    DataGrid,
    DataGridCellTemplate,
    EditScopesDialog,
    Page,
    PageActions,
    TranslatePipe,
  ],
  templateUrl: "./tokens-page.html",
  styleUrl: "./tokens-page.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TokensPage {
  private readonly api = inject(TokensApi);
  private readonly notifications = inject(Notifications);
  private readonly session = inject(Session);
  protected readonly i18n = inject(I18n);

  protected readonly tokens = signal<readonly TokenSummary[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal<string | null>(null);
  protected readonly createOpen = signal(false);
  protected readonly editing = signal<TokenSummary | null>(null);
  protected readonly editOpen = signal(false);
  protected readonly pending = signal<Pending | null>(null);
  protected readonly confirmOpen = signal(false);
  protected readonly rowId = (t: TokenSummary): string => t.id;
  protected readonly status = statusOf;

  protected readonly canRestrictScopes = this.session.canApprove;

  protected name(token: TokenSummary): string {
    return token.label || this.i18n.t("admin.tokens.noLabel");
  }

  protected accessLabel(token: TokenSummary): string {
    const read = token.scopes.includes("read");
    const write = token.scopes.includes("write");
    const base =
      read && write
        ? this.i18n.t("admin.tokens.access.readWrite")
        : this.i18n.t(read ? "admin.tokens.access.readOnly" : "admin.tokens.access.writeOnly");
    const extras = [
      ...(token.trusted_write ? [this.i18n.t("admin.tokens.access.noAsking")] : []),
      ...(token.use_secrets ? [this.i18n.t("admin.tokens.access.secrets")] : []),
    ];
    return [base, ...extras].join(", ");
  }

  /** Let a token's agent use my secrets, or not. */
  protected async toggleSecrets(token: TokenSummary): Promise<void> {
    this.error.set(null);
    try {
      await this.api.setUseSecrets(token.id, !token.use_secrets);
      await this.reload();
    } catch (e) {
      this.error.set(this.i18n.error(e));
    }
  }

  /** Let a token's agent save without asking, or require asking again. */
  protected async toggleTrusted(token: TokenSummary): Promise<void> {
    this.error.set(null);
    try {
      await this.api.setTrustedWrite(token.id, !token.trusted_write);
      await this.reload();
    } catch (e) {
      this.error.set(this.i18n.error(e));
    }
  }

  protected statusLabel(token: TokenSummary): string {
    return this.i18n.t(STATUS_LABEL[statusOf(token)]);
  }

  protected badge(token: TokenSummary): BadgeStatus {
    return STATUS_BADGE[statusOf(token)];
  }

  private day(iso?: string | null): string {
    return iso == null ? "—" : this.i18n.date(iso);
  }

  private moment(iso?: string | null): string {
    return iso == null ? "—" : this.i18n.dateTime(iso);
  }

  protected readonly columns = computed<readonly DataGridColumn<TokenSummary>[]>(() => {
    this.i18n.language();
    return [
      { id: "label", header: this.i18n.t("admin.tokens.label"), value: (t) => this.name(t) },
      {
        id: "status",
        header: this.i18n.t("admin.tokens.status"),
        value: (t) => this.statusLabel(t),
        width: "7rem",
      },
      {
        id: "access",
        header: this.i18n.t("admin.tokens.access"),
        value: (t) => this.accessLabel(t),
        width: "14rem",
      },
      {
        id: "created",
        header: this.i18n.t("admin.tokens.created"),
        value: (t) => this.day(t.created_at),
        width: "7rem",
      },
      {
        id: "expires",
        header: this.i18n.t("admin.tokens.expires"),
        value: (t) => this.day(t.expires_at),
        width: "7rem",
      },
      {
        id: "lastUsed",
        header: this.i18n.t("admin.tokens.lastUsed"),
        value: (t) => this.moment(t.last_used_at),
        width: "11rem",
      },
      { id: "actions", header: "", value: () => "", sortable: false, width: "40rem" },
    ];
  });

  protected readonly pendingHeading = computed(() => {
    const p = this.pending();
    if (p === null) return "";
    return this.i18n.t(
      p.kind === "revoke" ? "admin.tokens.revokeTitle" : "admin.tokens.deleteTitle",
    );
  });
  protected readonly pendingMessage = computed(() => {
    const p = this.pending();
    if (p === null) return "";
    return this.i18n.t(
      p.kind === "revoke" ? "admin.tokens.revokeMessage" : "admin.tokens.deleteMessage",
      {
        label: this.name(p.token),
      },
    );
  });
  protected readonly pendingConfirm = computed(() =>
    this.i18n.t(this.pending()?.kind === "revoke" ? "admin.tokens.revoke" : "common.delete"),
  );

  constructor() {
    void this.reload();
  }

  protected async reload(): Promise<void> {
    this.loading.set(true);
    try {
      this.tokens.set(await this.api.list());
      this.error.set(null);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.loading.set(false);
    }
  }

  protected edit(token: TokenSummary): void {
    this.editing.set(token);
    this.editOpen.set(true);
  }

  protected ask(token: TokenSummary, kind: Pending["kind"]): void {
    this.pending.set({ token, kind });
    this.confirmOpen.set(true);
  }

  protected readonly run = async (): Promise<void> => {
    const p = this.pending();
    if (p === null) return;
    if (p.kind === "revoke") await this.api.revoke(p.token.id);
    else await this.api.delete(p.token.id);
    this.notifications.show({ status: "positive", title: this.pendingConfirm() });
    await this.reload();
  };
}
