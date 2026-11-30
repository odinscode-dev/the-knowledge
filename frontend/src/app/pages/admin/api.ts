import { Injectable, inject } from "@angular/core";
import * as v from "valibot";
import { Api } from "../../api/http";
import { list } from "../../lib/schemas";
import { type Group, groupSchema } from "../knowledge/schemas";
import {
  type AdminUser,
  type AuditChange,
  type AuditPage,
  type AuditStats,
  adminUserSchema,
  auditChangeSchema,
  auditPageSchema,
  auditStatsSchema,
  type BackupOverview,
  type BackupTargetKind,
  type BackupTargetSettings,
  type BackupTargetState,
  backupOverviewSchema,
  backupTargetStateSchema,
  type CuratorGapOutcome,
  type CuratorGaps,
  type CuratorKind,
  type CuratorReport,
  type CuratorSeverity,
  type CuratorTwins,
  curatorGapsSchema,
  curatorReportSchema,
  curatorTwinsSchema,
  type MailSecurity,
  type Membership,
  membershipSchema,
  type NotificationLogEntry,
  type NotificationSettings,
  type NotificationsState,
  type NotificationTestResult,
  notificationLogSchema,
  notificationsStateSchema,
  notificationTestSchema,
  passwordResetSchema,
  type SearchChannel,
  type SearchStats,
  type SystemOverview,
  searchStatsSchema,
  systemOverviewSchema,
  type UserRole,
} from "./schemas";

export interface CreateUserInput {
  login: string;
  password: string;
  displayName: string;
  firstName: string;
  lastName: string;
  role: UserRole;
  groupIds: readonly string[];
}

export interface UpdateUserInput {
  displayName: string;
  firstName: string;
  lastName: string;
  role: UserRole;
  groupIds: readonly string[];
}

export interface AuditFilters {
  targetType: string;
  action: string;
  actor: string;
  /** Free text over who, what, the target's name and the details. */
  query: string;
  channel: string;
  since: string;
  until: string;
}

/** An undefined part means all. */
export interface CuratorFilter {
  kind: CuratorKind | undefined;
  severity: CuratorSeverity | undefined;
}

/** Secrets go in and never come out; a blank one on an edit keeps the stored value. */
export interface BackupTargetInput {
  kind: BackupTargetKind;
  settings: BackupTargetSettings;
  secrets: {
    access_key?: string;
    secret_key?: string;
    password?: string;
    private_key?: string;
    crypt_passphrase?: string;
  };
  enabled: boolean;
}

/**
 * The address and the signing secret go in and never come out; an empty one on an edit keeps the
 * stored value, `remove_signing_secret` drops the secret.
 */
export interface NotificationInput {
  url: string;
  signing_secret: string;
  remove_signing_secret: boolean;
  enabled: boolean;
  settings: NotificationSettings;
}

/** What the e-mail dialog sends; an empty password keeps the stored one. */
export interface EmailInput {
  host: string;
  port: number;
  security: MailSecurity;
  username: string;
  password: string;
  remove_password: boolean;
  from: string;
  to: readonly string[];
  enabled: boolean;
  settings: NotificationSettings;
}

const id = encodeURIComponent;

/**
 * Every call of the administration pages. They run under the caller's own session; row-level
 * security decides admin-only writes server-side, and a refusal comes back as an error.
 */
@Injectable({ providedIn: "root" })
export class AdminApi {
  private readonly api = inject(Api);

  // --- Users ---

  async users(): Promise<AdminUser[]> {
    const body = await this.api.get(
      "/api/v1/users",
      v.object({ users: list(adminUserSchema) }),
      "could not load the users",
    );
    return body.users;
  }

  createUser(input: CreateUserInput): Promise<AdminUser> {
    return this.api.post(
      "/api/v1/users",
      {
        login: input.login,
        password: input.password,
        display_name: input.displayName,
        first_name: input.firstName,
        last_name: input.lastName,
        role: input.role,
        group_ids: input.groupIds,
      },
      adminUserSchema,
      "could not create the user",
    );
  }

  updateUser(userId: string, input: UpdateUserInput): Promise<AdminUser> {
    return this.api.patch(
      `/api/v1/users/${id(userId)}`,
      {
        display_name: input.displayName,
        first_name: input.firstName,
        last_name: input.lastName,
        role: input.role,
        group_ids: input.groupIds,
      },
      adminUserSchema,
      "could not change the user",
    );
  }

  deleteUser(userId: string): Promise<void> {
    return this.api.send(
      "DELETE",
      `/api/v1/users/${id(userId)}`,
      undefined,
      "could not delete the user",
    );
  }

  /**
   * An admin's generic reset: the account gets a fresh random password at once and is forced to
   * replace it at the next sign-in. The password comes back once, for the admin to hand over.
   */
  resetPassword(userId: string): Promise<{ password: string }> {
    return this.api.post(
      `/api/v1/users/${id(userId)}/reset-password`,
      undefined,
      passwordResetSchema,
      "could not reset the password",
    );
  }

  // --- Groups (reading them is KnowledgeApi.writableGroups) ---

  createGroup(name: string, description: string): Promise<Group> {
    return this.api.post(
      "/api/v1/groups",
      { name, description },
      groupSchema,
      "could not create the group",
    );
  }

  updateGroup(groupId: string, name: string, description: string): Promise<Group> {
    return this.api.patch(
      `/api/v1/groups/${id(groupId)}`,
      { name, description },
      groupSchema,
      "could not change the group",
    );
  }

  deleteGroup(groupId: string): Promise<void> {
    return this.api.send(
      "DELETE",
      `/api/v1/groups/${id(groupId)}`,
      undefined,
      "could not delete the group",
    );
  }

  // --- Memberships ---

  async memberships(): Promise<Membership[]> {
    const body = await this.api.get(
      "/api/v1/memberships",
      v.object({ memberships: list(membershipSchema) }),
      "could not load the memberships",
    );
    return body.memberships;
  }

  createMembership(userId: string, groupId: string): Promise<Membership> {
    return this.api.post(
      "/api/v1/memberships",
      { user_id: userId, group_id: groupId },
      membershipSchema,
      "could not add the member",
    );
  }

  deleteMembership(membershipId: string): Promise<void> {
    return this.api.send(
      "DELETE",
      `/api/v1/memberships/${id(membershipId)}`,
      undefined,
      "could not remove the member",
    );
  }

  // --- System, audit, statistics ---

  systemOverview(): Promise<SystemOverview> {
    return this.api.get(
      "/api/v1/admin/system",
      systemOverviewSchema,
      "could not load the system overview",
    );
  }

  audit(filters: AuditFilters, cursor?: string): Promise<AuditPage> {
    const params = new URLSearchParams();
    if (filters.targetType !== "") params.set("target_type", filters.targetType);
    if (filters.action !== "") params.set("action", filters.action);
    if (filters.actor.trim() !== "") params.set("actor", filters.actor.trim());
    if (filters.query.trim() !== "") params.set("q", filters.query.trim());
    if (filters.channel !== "") params.set("channel", filters.channel);
    if (filters.since !== "") params.set("since", filters.since);
    if (filters.until !== "") params.set("until", filters.until);
    if (cursor !== undefined) params.set("cursor", cursor);
    const query = params.toString();
    return this.api.get(
      `/api/v1/admin/audit${query === "" ? "" : `?${query}`}`,
      auditPageSchema,
      "could not load the audit log",
    );
  }

  auditChange(eventId: string): Promise<AuditChange> {
    return this.api.get(
      `/api/v1/admin/audit/${id(eventId)}/change`,
      auditChangeSchema,
      "could not load the change",
    );
  }

  auditStats(days: number): Promise<AuditStats> {
    return this.api.get(
      `/api/v1/admin/audit-stats?days=${days}`,
      auditStatsSchema,
      "could not load the activity",
    );
  }

  searchStats(days: number, channel: SearchChannel, limit = 10): Promise<SearchStats> {
    return this.api.get(
      `/api/v1/admin/search-stats?days=${days}&limit=${limit}&channel=${channel}`,
      searchStatsSchema,
      "could not load the search statistics",
    );
  }

  // --- Curator (admin and supervisor) ---

  private curatorQuery(filter: CuratorFilter, format?: "json" | "markdown"): string {
    const params = new URLSearchParams({ limit: "1000" });
    if (filter.kind !== undefined) params.set("kind", filter.kind);
    if (filter.severity !== undefined) params.set("severity", filter.severity);
    if (format !== undefined) params.set("format", format);
    return `/api/v1/admin/curator?${params.toString()}`;
  }

  curatorReport(filter: CuratorFilter): Promise<CuratorReport> {
    return this.api.get(
      this.curatorQuery(filter),
      curatorReportSchema,
      "could not load the curator report",
    );
  }

  /** Where the browser downloads the report as a file (the session cookie goes along). */
  curatorExportUrl(filter: CuratorFilter, format: "json" | "markdown"): string {
    return this.curatorQuery(filter, format);
  }

  /** Accept a finding until the end of a day, for a reason (admin only). */
  muteFinding(kind: CuratorKind, documentId: string, reason: string, until: Date): Promise<void> {
    return this.api.send(
      "POST",
      "/api/v1/admin/curator/mutes",
      { kind, document_id: documentId, reason, until: until.toISOString() },
      "could not mute the finding",
    );
  }

  unmuteFinding(kind: CuratorKind, documentId: string): Promise<void> {
    return this.api.send(
      "DELETE",
      `/api/v1/admin/curator/mutes/${id(kind)}/${id(documentId)}`,
      undefined,
      "could not lift the mute",
    );
  }

  curatorTwins(a: string, b: string): Promise<CuratorTwins> {
    const params = new URLSearchParams({ a, b });
    return this.api.get(
      `/api/v1/admin/curator/twins?${params.toString()}`,
      curatorTwinsSchema,
      "could not load the shared passages",
    );
  }

  curatorGaps(days: number, cursor = "", limit = 100): Promise<CuratorGaps> {
    const params = new URLSearchParams({ days: String(days), limit: String(limit) });
    if (cursor) params.set("cursor", cursor);
    return this.api.get(
      `/api/v1/admin/curator/gaps?${params.toString()}`,
      curatorGapsSchema,
      "could not load the gaps",
    );
  }

  /** Decide on a group of searches (admin only); a later decision replaces it. */
  decideGap(
    key: string,
    outcome: CuratorGapOutcome,
    reason: string,
    reference: string,
  ): Promise<void> {
    return this.api.send(
      "POST",
      "/api/v1/admin/curator/gaps/decisions",
      { key, outcome, reason, reference },
      "could not save the decision",
    );
  }

  undecideGap(key: string): Promise<void> {
    const params = new URLSearchParams({ key });
    return this.api.send(
      "DELETE",
      `/api/v1/admin/curator/gaps/decisions?${params.toString()}`,
      undefined,
      "could not lift the decision",
    );
  }

  // --- Backups ---

  backups(): Promise<BackupOverview> {
    return this.api.get(
      "/api/v1/admin/backups",
      backupOverviewSchema,
      "could not load the backups",
    );
  }

  backupTarget(): Promise<BackupTargetState> {
    return this.api.get(
      "/api/v1/admin/backup-target",
      backupTargetStateSchema,
      "could not load the backup target",
    );
  }

  saveBackupTarget(input: BackupTargetInput): Promise<BackupTargetState> {
    return this.api.put(
      "/api/v1/admin/backup-target",
      input,
      backupTargetStateSchema,
      "could not save the backup target",
    );
  }

  removeBackupTarget(): Promise<void> {
    return this.api.send(
      "DELETE",
      "/api/v1/admin/backup-target",
      undefined,
      "could not remove the backup target",
    );
  }

  /** Asks the backup container to copy now; the outcome shows in the backups tile. */
  requestOffsiteCopy(): Promise<void> {
    return this.api.send(
      "POST",
      "/api/v1/admin/backup-target/sync",
      undefined,
      "could not start the copy",
    );
  }

  // --- Notifications ---

  notifications(): Promise<NotificationsState> {
    return this.api.get(
      "/api/v1/admin/notifications",
      notificationsStateSchema,
      "could not load the notifications",
    );
  }

  saveNotifications(input: NotificationInput): Promise<NotificationsState> {
    return this.api.put(
      "/api/v1/admin/notifications",
      input,
      notificationsStateSchema,
      "could not save the notifications",
    );
  }

  removeNotifications(): Promise<void> {
    return this.api.send(
      "DELETE",
      "/api/v1/admin/notifications",
      undefined,
      "could not remove the notifications",
    );
  }

  sendTestNotification(): Promise<NotificationTestResult> {
    return this.api.post(
      "/api/v1/admin/notifications/test",
      undefined,
      notificationTestSchema,
      "could not send the test message",
    );
  }

  saveEmail(input: EmailInput): Promise<NotificationsState> {
    return this.api.put(
      "/api/v1/admin/notifications/email",
      input,
      notificationsStateSchema,
      "could not save the e-mail channel",
    );
  }

  removeEmail(): Promise<void> {
    return this.api.send(
      "DELETE",
      "/api/v1/admin/notifications/email",
      undefined,
      "could not remove the e-mail channel",
    );
  }

  sendTestEmail(): Promise<NotificationTestResult> {
    return this.api.post(
      "/api/v1/admin/notifications/email/test",
      undefined,
      notificationTestSchema,
      "could not send the test message",
    );
  }

  async notificationLog(): Promise<NotificationLogEntry[]> {
    const body = await this.api.get(
      "/api/v1/admin/notifications/log",
      notificationLogSchema,
      "could not load the notification log",
    );
    return body.entries;
  }
}
