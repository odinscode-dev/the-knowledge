// What the backend's admin and account routes answer with. The types the pages use are derived
// from these schemas, so what is checked and what is typed cannot drift.

import * as v from "valibot";
import { list } from "../../lib/schemas";

// The four global account roles (backend profiles.role).
export const USER_ROLES = ["admin", "supervisor", "user1", "user2"] as const;
export type UserRole = (typeof USER_ROLES)[number];

/**
 * One row of GET /api/v1/users: a provisioned person's profile. `login` is the short name they
 * sign in with (never a real email). `group_ids`/`group_names` are every group they belong to.
 */
export const adminUserSchema = v.object({
  user_id: v.string(),
  login: v.string(),
  display_name: v.string(),
  first_name: v.string(),
  last_name: v.string(),
  role: v.picklist(USER_ROLES),
  group_ids: list(v.string()),
  group_names: list(v.string()),
  must_change_password: v.boolean(),
});
export type AdminUser = v.InferOutput<typeof adminUserSchema>;

/**
 * One row of GET /api/v1/memberships: that a user belongs to a group. A membership carries no
 * role; it is simply the read/publish grant for that group.
 */
export const membershipSchema = v.object({
  id: v.string(),
  user_id: v.string(),
  group_id: v.string(),
  // When the user joined the group, ISO 8601.
  created_at: v.string(),
});
export type Membership = v.InferOutput<typeof membershipSchema>;

/** The new password of an account after an admin reset it, shown exactly once. */
export const passwordResetSchema = v.object({ password: v.string() });

export const systemOverviewSchema = v.object({
  disk: v.nullable(
    v.object({ total_bytes: v.number(), used_bytes: v.number(), available_bytes: v.number() }),
  ),
  database: v.nullable(v.object({ size_bytes: v.number() })),
  storage: v.nullable(v.object({ file_count: v.number(), size_bytes: v.number() })),
  /** Recent durations per MCP tool and per search/indexing phase, slowest median first. */
  latency: v.optional(
    list(
      v.object({
        name: v.string(),
        count: v.number(),
        p50_ms: v.number(),
        p95_ms: v.number(),
        max_ms: v.number(),
      }),
    ),
    [],
  ),
});
export type SystemOverview = v.InferOutput<typeof systemOverviewSchema>;

const auditChannel = v.picklist(["web", "api", "system", ""]);

/** One audited write. `channel` and `actor_role` are "" for rows written before they were kept. */
export const auditEventSchema = v.object({
  id: v.string(),
  occurred_at: v.string(),
  supabase_user_id: v.string(),
  actor_name: v.string(),
  target_type: v.string(),
  target_id: v.string(),
  action: v.string(),
  detail: v.pipe(
    v.nullable(v.record(v.string(), v.unknown())),
    v.transform((detail) => detail ?? {}),
  ),
  actor_role: v.string(),
  channel: auditChannel,
  token_id: v.string(),
  token_label: v.string(),
});
export type AuditEvent = v.InferOutput<typeof auditEventSchema>;

export const auditPageSchema = v.object({
  events: list(auditEventSchema),
  next_cursor: v.optional(v.string()),
});
export type AuditPage = v.InferOutput<typeof auditPageSchema>;

/**
 * What one audited document write did, before and after. A creation has no "before". `reason`
 * says why nothing can be shown.
 */
const auditChangeStateSchema = v.object({
  title: v.string(),
  text: v.string(),
  text_is_approximate: v.boolean(),
  version: v.optional(v.number()),
});
export type AuditChangeState = v.InferOutput<typeof auditChangeStateSchema>;

export const auditChangeSchema = v.object({
  available: v.boolean(),
  reason: v.optional(v.string()),
  action: v.string(),
  change: v.optional(
    v.object({
      before: v.nullable(auditChangeStateSchema),
      after: auditChangeStateSchema,
      after_is_current: v.boolean(),
    }),
  ),
});
export type AuditChange = v.InferOutput<typeof auditChangeSchema>;

/**
 * Where a search came from: the web interface, or an agent over MCP. The two are counted apart,
 * since an agent's sentences would bury what people search for.
 */
export const SEARCH_CHANNELS = ["web", "mcp"] as const;
export type SearchChannel = (typeof SEARCH_CHANNELS)[number];

export const searchStatsSchema = v.object({
  days: v.number(),
  // What total_searches, distinct_terms and top are limited to; "" = both.
  channel: v.picklist(["web", "mcp", ""]),
  total_searches: v.number(),
  distinct_terms: v.number(),
  // Always both channels, whatever the filter.
  by_channel: v.object({ web: v.number(), mcp: v.number() }),
  top: list(v.object({ term: v.string(), searches: v.number() })),
  // One entry per day of the window, oldest first, zero-filled; both channels.
  daily: list(
    v.object({ day: v.string(), searches: v.number(), web: v.number(), mcp: v.number() }),
  ),
});
export type SearchStats = v.InferOutput<typeof searchStatsSchema>;

export const auditStatsSchema = v.object({
  days: v.number(),
  total: v.number(),
  by_channel: list(v.object({ channel: v.picklist(["web", "api", "system"]), count: v.number() })),
  by_action: list(v.object({ target_type: v.string(), action: v.string(), count: v.number() })),
  daily: list(v.object({ day: v.string(), web: v.number(), api: v.number(), sys: v.number() })),
});
export type AuditStats = v.InferOutput<typeof auditStatsSchema>;

export const BACKUP_HEALTH = ["ok", "stale", "failed", "never", "not_configured"] as const;

/** The last restore drill (scripts/restore-drill.sh). */
export const DRILL_STATES = ["never", "ok", "stale", "failed"] as const;
export type DrillState = (typeof DRILL_STATES)[number];
export type BackupHealth = (typeof BACKUP_HEALTH)[number];

export const OFFSITE_STATES = ["none", "disabled", "pending", "ok", "stale", "failed"] as const;
export type OffsiteState = (typeof OFFSITE_STATES)[number];

export const BACKUP_TARGET_KINDS = ["s3", "sftp"] as const;
export type BackupTargetKind = (typeof BACKUP_TARGET_KINDS)[number];

/** The off-site part of the backup overview: never more than a short label, and no secrets. */
const offsiteViewSchema = v.object({
  state: v.picklist(OFFSITE_STATES),
  kind: v.optional(v.picklist(BACKUP_TARGET_KINDS)),
  label: v.optional(v.string()),
  last_attempt_at: v.optional(v.string()),
  last_success_at: v.optional(v.string()),
  message: v.optional(v.string()),
  last_set: v.optional(v.string()),
  remote_sets: v.number(),
  remote_bytes: v.number(),
});
export type OffsiteView = v.InferOutput<typeof offsiteViewSchema>;

export const backupOverviewSchema = v.object({
  health: v.picklist(BACKUP_HEALTH),
  status: v.optional(
    v.object({
      last_attempt_at: v.string(),
      last_success_at: v.optional(v.string()),
      ok: v.boolean(),
      message: v.optional(v.string()),
      last_set: v.optional(v.string()),
      duration_ms: v.number(),
      size_bytes: v.number(),
    }),
  ),
  sets: list(
    v.object({
      name: v.string(),
      created_at: v.string(),
      size_bytes: v.number(),
      has_files: v.boolean(),
      has_graph: v.boolean(),
    }),
  ),
  total_bytes: v.number(),
  offsite: offsiteViewSchema,
  drill: v.object({
    state: v.picklist(DRILL_STATES),
    at: v.optional(v.string()),
    set: v.optional(v.string()),
    duration_ms: v.optional(v.number()),
    failures: list(v.string()),
    reason: v.optional(v.string()),
  }),
  // When the daily backup runs next; absent until the backup container has said.
  schedule: v.optional(
    v.object({
      at: v.string(),
      timezone: v.string(),
      source: v.picklist(["env", "dashboard"]),
      next_run: v.string(),
    }),
  ),
});
export type BackupOverview = v.InferOutput<typeof backupOverviewSchema>;

const backupTargetSettingsSchema = v.object({
  endpoint: v.optional(v.string()),
  region: v.optional(v.string()),
  bucket: v.optional(v.string()),
  ca_cert: v.optional(v.string()),
  host: v.optional(v.string()),
  port: v.optional(v.number()),
  user: v.optional(v.string()),
  host_key: v.optional(v.string()),
  path: v.optional(v.string()),
});
export type BackupTargetSettings = v.InferOutput<typeof backupTargetSettingsSchema>;

export const backupTargetStateSchema = v.object({
  // False when the deployment has no secrets key: credentials cannot be stored.
  key_available: v.boolean(),
  target: v.nullable(
    v.object({
      kind: v.picklist(BACKUP_TARGET_KINDS),
      settings: backupTargetSettingsSchema,
      enabled: v.boolean(),
      updated_at: v.string(),
    }),
  ),
});
export type BackupTargetState = v.InferOutput<typeof backupTargetStateSchema>;
export type BackupTarget = NonNullable<BackupTargetState["target"]>;

// --- Notifications (admin only) ---------------------------------------------------

/** The events a webhook can subscribe to, in the order the dashboard lists them. */
export const NOTIFICATION_EVENTS = [
  "backup",
  "offsite",
  "drill",
  "health",
  "approvals",
  "expiring",
  "security",
  "digest",
] as const;
export type NotificationEvent = (typeof NOTIFICATION_EVENTS)[number];

const notificationSettingsSchema = v.object({
  events: list(v.picklist(NOTIFICATION_EVENTS)),
  approvals_after_hours: v.number(),
  expiring_within_days: v.number(),
  /** When the weekly overview goes out: 1 = Monday … 7 = Sunday, hour 0–23. */
  digest_weekday: v.optional(v.number(), 1),
  digest_hour: v.optional(v.number(), 8),
});
export type NotificationSettings = v.InferOutput<typeof notificationSettingsSchema>;

/** How the SMTP connection is secured. */
export const MAIL_SECURITIES = ["starttls", "tls", "none"] as const;
export type MailSecurity = (typeof MAIL_SECURITIES)[number];

/**
 * GET /api/v1/admin/notifications. The webhook's address and signing secret never come back:
 * `target` is scheme and host only, `has_signing_secret` says whether one is stored.
 */
export const notificationsStateSchema = v.object({
  // False when the deployment has no secrets key: the webhook cannot be stored.
  key_available: v.boolean(),
  webhook: v.nullable(
    v.object({
      target: v.string(),
      has_signing_secret: v.boolean(),
      enabled: v.boolean(),
      settings: notificationSettingsSchema,
      updated_at: v.string(),
    }),
  ),
  /** The e-mail channel: everything but the password, which never comes back. */
  email: v.nullable(
    v.object({
      host: v.string(),
      port: v.number(),
      security: v.picklist(MAIL_SECURITIES),
      username: v.string(),
      from: v.string(),
      to: list(v.string()),
      has_password: v.boolean(),
      enabled: v.boolean(),
      settings: notificationSettingsSchema,
      updated_at: v.string(),
    }),
  ),
  defaults: v.object({ approvals_after_hours: v.number(), expiring_within_days: v.number() }),
  limits: v.object({ max_approvals_after_hours: v.number(), max_expiring_within_days: v.number() }),
});
export type NotificationsState = v.InferOutput<typeof notificationsStateSchema>;
export type Webhook = NonNullable<NotificationsState["webhook"]>;
export type EmailChannel = NonNullable<NotificationsState["email"]>;

/** The answer to "send a test message": the call worked, the result says whether it arrived. */
export const notificationTestSchema = v.object({
  ok: v.boolean(),
  status: v.optional(v.number()),
  detail: v.optional(v.string()),
});
export type NotificationTestResult = v.InferOutput<typeof notificationTestSchema>;

export const NOTIFICATION_CHANNELS = ["webhook", "email"] as const;
export type NotificationChannelKind = (typeof NOTIFICATION_CHANNELS)[number];

export const NOTIFICATION_STATES = ["firing", "resolved", "test", "digest"] as const;

export const notificationLogSchema = v.object({
  entries: list(
    v.object({
      at: v.string(),
      /** Rows from before there was a second channel are the webhook's. */
      channel: v.optional(v.picklist(NOTIFICATION_CHANNELS), "webhook"),
      event: v.string(),
      state: v.picklist(NOTIFICATION_STATES),
      ok: v.boolean(),
      http_status: v.optional(v.number()),
      detail: v.optional(v.string()),
    }),
  ),
});
export type NotificationLogEntry = v.InferOutput<typeof notificationLogSchema>["entries"][number];

/** The checks of the curator, in the order the report sorts them within a severity. */
export const CURATOR_KINDS = [
  "no_chunks",
  "no_department",
  "expired",
  "broken_reference",
  "reference_to_invalid",
  "malformed_reference",
  "no_relations",
  "expiring",
  "stale_pending",
  "stale_rejected",
  "too_large",
  "chunks_at_limit",
  "heading_only",
  "torn_intro",
  "legacy_reference",
  "duplicate_candidate",
  "seed_outdated",
] as const;
export type CuratorKind = (typeof CURATOR_KINDS)[number];

export const CURATOR_SEVERITIES = ["high", "medium", "low"] as const;
export type CuratorSeverity = (typeof CURATOR_SEVERITIES)[number];

const curatorRunSchema = v.object({
  started_at: v.string(),
  finished_at: v.nullable(v.string()),
  open_count: v.nullable(v.number()),
  // "" when the run did not fail.
  error: v.string(),
});
export type CuratorRun = v.InferOutput<typeof curatorRunSchema>;

const curatorFindingSchema = v.object({
  kind: v.picklist(CURATOR_KINDS),
  severity: v.picklist(CURATOR_SEVERITIES),
  document_id: v.string(),
  // "" for a document the reader cannot see.
  title: v.string(),
  // The numbers of the check; which ones depends on the kind.
  detail: v.object({
    chars: v.optional(v.number()),
    chunks: v.optional(v.number()),
    at_limit: v.optional(v.number()),
    heading_only: v.optional(v.number()),
    torn: v.optional(v.number()),
    valid_until: v.optional(v.string()),
    since: v.optional(v.string()),
    // References: how many, and the targets or the names they were made with.
    count: v.optional(v.number()),
    targets: v.optional(v.array(v.string())),
    names: v.optional(v.array(v.string())),
    // Duplicate candidates: the other documents and how much they share.
    partners: v.optional(
      v.array(v.object({ document_id: v.string(), twins: v.number(), share: v.number() })),
    ),
  }),
  first_seen_at: v.string(),
  last_seen_at: v.string(),
  new: v.boolean(),
});

export const curatorReportSchema = v.object({
  enabled: v.boolean(),
  interval_hours: v.number(),
  last_run: v.optional(v.nullable(curatorRunSchema), null),
  last_success: v.optional(v.nullable(curatorRunSchema), null),
  counts: list(
    v.object({
      kind: v.picklist(CURATOR_KINDS),
      severity: v.picklist(CURATOR_SEVERITIES),
      open: v.number(),
    }),
  ),
  muted: v.number(),
  total: v.number(),
  findings: list(curatorFindingSchema),
  // What the last run no longer found.
  resolved: list(curatorFindingSchema),
  // Findings an admin accepted, in force.
  mutes: list(
    v.object({
      kind: v.picklist(CURATOR_KINDS),
      document_id: v.string(),
      title: v.string(),
      reason: v.string(),
      until: v.string(),
      muted_by_name: v.string(),
      created_at: v.string(),
    }),
  ),
  // Open findings after each recent run, oldest first.
  history: list(v.object({ started_at: v.string(), open: v.number() })),
});
export type CuratorReport = v.InferOutput<typeof curatorReportSchema>;
export type CuratorFinding = CuratorReport["findings"][number];
export type CuratorMute = CuratorReport["mutes"][number];

/** The passages two duplicate candidates share, side by side. */
export const curatorTwinsSchema = v.object({
  a: v.object({ document_id: v.string(), title: v.string() }),
  b: v.object({ document_id: v.string(), title: v.string() }),
  pairs: list(
    v.object({
      index_a: v.number(),
      index_b: v.number(),
      distance: v.number(),
      // "" when the reader may not see the passage.
      text_a: v.string(),
      text_b: v.string(),
    }),
  ),
});
export type CuratorTwins = v.InferOutput<typeof curatorTwinsSchema>;

/** What an admin may decide about a gap candidate. */
export const CURATOR_GAP_OUTCOMES = ["gap", "findability", "ignore"] as const;
export type CuratorGapOutcome = (typeof CURATOR_GAP_OUTCOMES)[number];

const curatorGapSchema = v.object({
  // The group: the distinct words of the term, sorted; the id a decision refers to.
  key: v.string(),
  // The spelling searched most often, and how many spellings the group holds.
  term: v.string(),
  variants: v.number(),
  searches: v.number(),
  web: v.number(),
  mcp: v.number(),
  first_day: v.string(),
  last_day: v.string(),
  // null when most of the searches found no vector hit at all.
  median_distance: v.nullable(v.number()),
  no_vector_share: v.number(),
  full_text_share: v.number(),
  // "" for none; top_title "" also when the reader may not see it.
  top_document_id: v.string(),
  top_title: v.string(),
  decision: v.nullable(
    v.object({
      key: v.string(),
      outcome: v.picklist(CURATOR_GAP_OUTCOMES),
      reason: v.string(),
      reference: v.string(),
      decided_by_name: v.string(),
      decided_at: v.string(),
    }),
  ),
});

/** The knowledge gap analysis of a window of days. */
export const curatorGapsSchema = v.object({
  enabled: v.boolean(),
  days: v.number(),
  weak_distance: v.number(),
  min_searches: v.number(),
  searches: v.number(),
  groups: v.number(),
  candidate_total: v.number(),
  candidate_next_cursor: v.optional(v.string(), ""),
  candidates: list(curatorGapSchema),
  decided: list(curatorGapSchema),
});
export type CuratorGaps = v.InferOutput<typeof curatorGapsSchema>;
export type CuratorGap = CuratorGaps["candidates"][number];
