import type { BadgeStatus } from "@odinscode/carbide-ng-core";
import type { MessageKey } from "../../../i18n/translate";
import type { BackupHealth, DrillState, OffsiteState } from "../schemas";

export const HEALTH_BADGE: Record<BackupHealth, BadgeStatus> = {
  ok: "positive",
  stale: "critical",
  failed: "negative",
  never: "critical",
  not_configured: "neutral",
};

export const HEALTH_LABEL: Record<BackupHealth, MessageKey> = {
  ok: "admin.backups.health.ok",
  stale: "admin.backups.health.stale",
  failed: "admin.backups.health.failed",
  never: "admin.backups.health.never",
  not_configured: "admin.backups.health.not_configured",
};

/** The hint under the state; an up-to-date backup needs none, a failed one shows its message. */
export const HEALTH_HINT: Record<Exclude<BackupHealth, "ok" | "failed">, MessageKey> = {
  stale: "admin.backups.hint.stale",
  never: "admin.backups.hint.never",
  not_configured: "admin.backups.hint.not_configured",
};

export const OFFSITE_BADGE: Record<OffsiteState, BadgeStatus> = {
  none: "critical",
  disabled: "neutral",
  pending: "neutral",
  ok: "positive",
  stale: "critical",
  failed: "negative",
};

export const OFFSITE_LABEL: Record<OffsiteState, MessageKey> = {
  none: "admin.offsite.state.none",
  disabled: "admin.offsite.state.disabled",
  pending: "admin.offsite.state.pending",
  ok: "admin.offsite.state.ok",
  stale: "admin.offsite.state.stale",
  failed: "admin.offsite.state.failed",
};

export const DRILL_BADGE: Record<DrillState, BadgeStatus> = {
  never: "critical",
  ok: "positive",
  stale: "critical",
  failed: "negative",
};

export const DRILL_LABEL: Record<DrillState, MessageKey> = {
  never: "admin.drill.state.never",
  ok: "admin.drill.state.ok",
  stale: "admin.drill.state.stale",
  failed: "admin.drill.state.failed",
};

export const DRILL_NOTE: Record<"never" | "stale", MessageKey> = {
  never: "admin.drill.note.never",
  stale: "admin.drill.note.stale",
};

export const SCHEDULE_SOURCE: Record<"env" | "dashboard", MessageKey> = {
  env: "admin.schedule.source.env",
  dashboard: "admin.schedule.source.dashboard",
};
