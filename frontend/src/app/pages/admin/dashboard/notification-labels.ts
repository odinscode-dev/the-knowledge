import type { BadgeStatus } from "@odinscode/carbide-ng-core";
import type { MessageKey } from "../../../i18n/translate";
import type { NotificationChannelKind, NotificationEvent } from "../schemas";

export const EVENT_LABEL: Record<NotificationEvent, MessageKey> = {
  backup: "admin.notifications.event.backup",
  offsite: "admin.notifications.event.offsite",
  drill: "admin.notifications.event.drill",
  health: "admin.notifications.event.health",
  approvals: "admin.notifications.event.approvals",
  expiring: "admin.notifications.event.expiring",
  security: "admin.notifications.event.security",
  digest: "admin.notifications.event.digest",
};

export type LogState = "firing" | "resolved" | "test" | "digest";

export const LOG_STATE_LABEL: Record<LogState, MessageKey> = {
  firing: "admin.notifications.logState.firing",
  resolved: "admin.notifications.logState.resolved",
  test: "admin.notifications.logState.test",
  digest: "admin.notifications.logState.digest",
};

export const LOG_STATE_BADGE: Record<LogState, BadgeStatus> = {
  firing: "critical",
  resolved: "positive",
  test: "neutral",
  digest: "info",
};

export const CHANNEL_LABEL: Record<NotificationChannelKind, MessageKey> = {
  webhook: "admin.notifications.channel.webhook",
  email: "admin.notifications.channel.email",
};
