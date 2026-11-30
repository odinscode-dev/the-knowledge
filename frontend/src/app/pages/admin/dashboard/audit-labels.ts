import type { MessageKey } from "../../../i18n/translate";

/** The actions the backend writes today (internal/ingest, migration 0021). */
export const AUDIT_ACTIONS = [
  "create",
  "update",
  "restore_version",
  "purge_versions",
  "delete",
  "trash",
  "restore",
  "purge",
  "group_attach",
  "group_detach",
  "attachment_upload",
  "attachment_delete",
  "set_validity",
  "approve",
  "reject",
  "role_change",
  "password_reset",
  "revoke",
  "member_add",
  "member_remove",
  "curator_mute",
  "curator_unmute",
  "curator_gap_decide",
  "curator_gap_undecide",
] as const;
export type AuditAction = (typeof AUDIT_ACTIONS)[number];

export const ACTION_LABEL: Record<AuditAction, MessageKey> = {
  create: "admin.audit.actionName.create",
  update: "admin.audit.actionName.update",
  restore_version: "admin.audit.actionName.restore_version",
  purge_versions: "admin.audit.actionName.purge_versions",
  delete: "admin.audit.actionName.delete",
  trash: "admin.audit.actionName.trash",
  restore: "admin.audit.actionName.restore",
  purge: "admin.audit.actionName.purge",
  group_attach: "admin.audit.actionName.group_attach",
  group_detach: "admin.audit.actionName.group_detach",
  attachment_upload: "admin.audit.actionName.attachment_upload",
  attachment_delete: "admin.audit.actionName.attachment_delete",
  set_validity: "admin.audit.actionName.set_validity",
  approve: "admin.audit.actionName.approve",
  reject: "admin.audit.actionName.reject",
  role_change: "admin.audit.actionName.role_change",
  password_reset: "admin.audit.actionName.password_reset",
  revoke: "admin.audit.actionName.revoke",
  member_add: "admin.audit.actionName.member_add",
  member_remove: "admin.audit.actionName.member_remove",
  curator_mute: "admin.audit.actionName.curator_mute",
  curator_unmute: "admin.audit.actionName.curator_unmute",
  curator_gap_decide: "admin.audit.actionName.curator_gap_decide",
  curator_gap_undecide: "admin.audit.actionName.curator_gap_undecide",
};

/** The targets the audit log can be narrowed to, with the words for each. */
export const AUDIT_TARGETS: readonly { value: string; label: MessageKey }[] = [
  { value: "document", label: "admin.audit.targetDocuments" },
  { value: "department", label: "admin.audit.targetDepartments" },
  { value: "user", label: "admin.audit.targetUsers" },
  { value: "settings", label: "admin.audit.targetSettings" },
  { value: "token", label: "admin.audit.targetTokens" },
  { value: "backup_target", label: "admin.audit.targetBackupTarget" },
  { value: "group", label: "admin.audit.targetGroups" },
  { value: "search_term", label: "admin.audit.targetSearchTerms" },
];

export const AUDIT_ORIGINS: readonly { value: string; label: MessageKey }[] = [
  { value: "web", label: "admin.audit.originWeb" },
  { value: "api", label: "admin.audit.originApi" },
  { value: "system", label: "admin.audit.originSystem" },
];

/** The writes whose effect on the document can be shown: the others change no text. */
export const VIEWABLE_ACTIONS: readonly string[] = ["create", "update", "patch", "restore_version"];
