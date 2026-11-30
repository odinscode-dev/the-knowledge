import type { Message } from "./types";

// What the server answers when a request fails, by its error code — one entry
// per code the API defines (backend/internal/httpapi/errors.go and
// internal/backup/validation.go; a backend test holds the two lists together).
// The server's own English text stays in the API answer for agents and logs;
// these are the interface's words.
export const errorsEn = {
  "error.http_error": "The request failed ({status}).",

  // General
  "error.internal_error": "Something went wrong on the server.",
  "error.invalid_json": "The request could not be read.",
  "error.unauthenticated": "You are not signed in.",
  "error.admin_only": "Only an admin can do this.",
  "error.staff_only": "Only an admin or supervisor can do this.",
  "error.method_not_allowed": "This request is not allowed.",
  "error.endpoint_not_found": "There is no such endpoint.",
  "error.rate_limited": "Too many requests. Slow down and try again.",
  "error.body_unreadable": "The request body could not be read.",
  "error.multipart_invalid": "The upload could not be read.",
  "error.file_field_missing": "No file was sent.",
  "error.file_unreadable": "The file could not be read.",
  "error.query_required": "A search query is required.",
  "error.query_too_long": "The search query is too long: at most {max} characters.",
  "error.seed_required": "A starting point is required.",
  "error.seed_too_short": "The starting point is too short: give at least 3 characters of a name.",
  "error.traversal_too_broad":
    "The starting point matches too many connections: use a more specific name or fewer steps.",
  "error.days_invalid": "The number of days must be a positive whole number.",
  "error.limit_invalid": "The page size must be a positive whole number.",
  "error.cursor_invalid": "The cursor does not come from a previous page with the same sort order.",
  "error.sort_invalid": "Sort by creation date, change date or title.",
  "error.order_invalid": "The sort direction must be ascending or descending.",
  "error.status_invalid": "Unknown status filter.",
  "error.validity_invalid": "Unknown validity filter.",
  "error.attachments_invalid": "Unknown attachment filter.",
  "error.query_param_range": "{name} must be between 1 and {max}.",

  // Sign-in and account
  "error.login_invalid": "Invalid username or password.",
  "error.login_fields_required": "Username and password are required.",
  "error.login_name_invalid": "The username must not be empty and must not contain @ or spaces.",
  "error.auth_unavailable": "The sign-in service is not available.",
  "error.password_change_required": "The password must be changed first.",
  "error.password_required": "A password is required.",
  "error.new_password_required": "A new password is required.",
  "error.current_password_required": "Enter your current password.",
  "error.current_password_invalid": "The current password is wrong.",
  "error.password_needs_session":
    "The password can only be changed in the web interface, never through a token.",
  "error.password_weak": "The password does not meet the requirements ({detail}).",
  "error.profile_not_found": "No profile found.",
  "error.user_not_found": "No such user.",
  "error.user_exists": "A user with this name already exists.",
  "error.role_invalid": "The role must be admin, supervisor, user1 or user2.",
  "error.cannot_delete_self": "You cannot delete your own account.",
  "error.cannot_change_own_role": "You cannot change your own role.",

  // Groups, members and departments
  "error.group_required": "At least one group is required.",
  "error.groups_not_allowed":
    "Admin and supervisor accounts see every group and take no group assignment.",
  "error.group_unknown": "Every group must be an existing group.",
  "error.user_and_group_required": "A user and a group are required.",
  "error.group_id_required": "A group is required.",
  "error.membership_not_found": "No such membership.",
  "error.already_group_member": "Already a member of this group.",
  "error.member_add_forbidden": "You are not allowed to add this member.",
  "error.member_remove_forbidden": "You are not allowed to remove this member.",
  "error.name_reserved": "This name is reserved for the system.",
  "error.name_required": "A name is required.",
  "error.name_too_long": "The name must be {max} characters or fewer.",
  "error.name_charset":
    "The name may only contain letters, numbers, spaces, hyphens and underscores.",
  "error.group_not_found": "No such group.",
  "error.group_name_taken": "A group with this name already exists.",
  "error.group_create_forbidden": "You are not allowed to create groups.",
  "error.group_rename_forbidden": "You are not allowed to rename this group.",
  "error.group_delete_forbidden": "You are not allowed to delete this group.",
  "error.department_or_group_not_found": "No such department or group.",
  "error.group_attach_forbidden": "You are not allowed to give groups access to departments.",
  "error.group_detach_forbidden": "You are not allowed to remove groups' access to departments.",
  "error.group_already_attached": "This group already has access to this department.",
  "error.group_not_attached": "This group does not have access to this department.",
  "error.department_id_required": "A department is required.",
  "error.department_name_taken": "A department with this name already exists.",
  "error.department_create_forbidden": "You are not allowed to create departments.",
  "error.department_update_forbidden": "You are not allowed to change this department.",
  "error.department_delete_forbidden": "You are not allowed to delete this department.",
  "error.department_reserved_rename":
    "This department is reserved by the system and cannot be renamed.",
  "error.department_reserved_delete":
    "This department is reserved by the system and cannot be deleted.",
  "error.department_not_found_or_not_deletable": "No such department, or you may not delete it.",
  "error.department_not_found_or_not_changeable": "No such department, or you may not change it.",
  "error.department_required": "Choose a department to file the document under.",
  "error.no_departments":
    "There is no department yet. An admin has to create one before documents can be added.",
  "error.department_unknown": 'Unknown department: "{ref}".',

  // Documents
  "error.document_id_required": "A document is required.",
  "error.document_not_found": "No such document.",
  "error.document_not_found_or_hidden": "No such document, or you cannot see it.",
  "error.document_not_pending": "No such document, or it is already approved.",
  "error.document_not_rejectable": "No such document, or it is not waiting for approval.",
  "error.document_or_department_not_found": "No such document or department.",
  "error.document_and_attachment_required": "A document and an attachment are required.",
  "error.attachment_not_found": "No such attachment.",
  "error.attachment_too_large": "The attachment is larger than the limit of {max} MiB.",
  "error.upload_too_large": "The upload is larger than the limit of {max} MiB.",
  "error.title_required": "A title is required.",
  "error.no_content_to_store": "There is no content to store.",
  "error.no_content_to_ingest": "There is no content to add.",
  "error.file_not_stored": "No file is stored for this document.",
  "error.preview_unavailable": "No preview is available for this document.",
  "error.version_number_invalid": "Invalid version number.",
  "error.version_not_found": "No such version of this document.",
  "error.version_no_text": "This version has no text that can be restored.",
  "error.version_purge_forbidden": "Only an admin or a supervisor may purge archived versions.",
  "error.document_already_in_department": "The document is already in this department.",
  "error.document_not_in_department": "The document is not in this department.",
  "error.document_create_forbidden":
    "You are not allowed to create this document or to file it under one of these departments.",
  "error.approve_now_forbidden":
    "Only an admin or supervisor can file a document as approved right away.",
  "error.document_update_forbidden":
    "Only the document's creator, an admin or a supervisor may change it.",
  "error.document_delete_forbidden":
    "Only the document's creator, an admin or a supervisor may delete it.",
  "error.document_attach_forbidden":
    "Only the document's creator, an admin or a supervisor may attach files to it.",
  "error.attachment_delete_forbidden":
    "Only the document's creator, an admin or a supervisor may delete its attachments.",
  "error.validity_forbidden":
    "Only the document's creator, an admin or a supervisor may change its validity.",
  "error.validity_change_empty": "Nothing to change: give valid, valid from or valid until.",
  "error.validity_date_invalid": "Not a valid date ({detail}).",
  "error.validity_range_invalid": "The end of the validity must be after its start.",
  "error.validity_reason_too_long": "The reason is longer than {max} characters.",
  "error.document_restore_forbidden":
    "Only the document's creator, an admin or a supervisor may restore a version.",
  "error.document_reindex_forbidden":
    "Only the document's creator, an admin or a supervisor may re-index it.",
  "error.document_file_forbidden":
    "You are not allowed to file this document under that department.",
  "error.document_departments_forbidden":
    "You are not allowed to change this document's departments.",
  "error.reindex_sweep_forbidden": "Only an admin or supervisor may run a re-index sweep.",
  "error.approve_forbidden": "Only an admin or supervisor may approve.",
  "error.reject_forbidden": "Only an admin or supervisor may reject.",
  "error.reject_reason_required": "Say why the document is rejected.",
  "error.reject_reason_too_long": "The reason is longer than {max} characters.",
  "error.chunk_too_large":
    "A section is too large for the search index. Split it into smaller sections.",
  "error.chunks_invalid": "The passages are not valid ({detail}).",
  "error.extract_unsupported": "This file type cannot be read.",
  "error.extract_not_text": "The content is not readable text.",
  "error.no_stored_file_to_extract": "The document has no stored file to read again.",
  "error.entities_invalid": "The entities must be a JSON list.",
  "error.relations_invalid": "The relations must be a JSON list.",

  // Tokens
  "error.token_not_found": "No such token.",
  "error.token_restricted_create": "A restricted token cannot create tokens.",
  "error.token_restricted_scopes": "A restricted token cannot change token access.",
  "error.token_restrict_forbidden": "Only admins and supervisors can restrict a token's access.",
  "error.secrets_need_session":
    "Secrets are managed in the web interface only, never through a token.",
  "error.admin_needs_session":
    "This admin action is only possible in the web interface, never through a token.",
  "error.secret_invalid": "The secret cannot be stored: {reason}",
  "error.import_not_found": "There is no such import.",
  "error.import_not_ready": "The import is not ready (still reading, failed or already stored).",
  "error.import_invalid": "The import cannot do that: {reason}",
  "error.task_not_found": "No such task list or task.",
  "error.task_invalid": "The task list cannot do that: {reason}",
  "error.document_read_only":
    "This document mirrors a file in a repository and is read-only here: change the file in the repository.",
  "error.secret_not_found": "No such secret.",
  "error.token_trusted_needs_session":
    "Only a person signed in to the web interface can let a token save without asking or use secrets.",
  "error.token_update_empty": 'Nothing to change: send the access or "without asking".',
  "error.token_scope_forbidden": "Only admins and supervisors can change a token's access.",
  "error.scope_denied": 'This token does not have the "{scope}" access.',
  "error.scopes_required": "At least one kind of access is required.",
  "error.scope_unknown": 'Unknown access "{scope}" (allowed: read, write).',

  // Settings and audit log
  "error.company_name_too_long": "The company name must be {max} characters or fewer.",
  "error.language_invalid": "The language must be one of: {allowed}.",
  "error.audit_channel_invalid": "The origin must be web, API or system.",
  "error.audit_since_invalid": "Invalid start date: {detail}",
  "error.audit_until_invalid": "Invalid end date: {detail}",
  "error.audit_cursor_invalid": "Invalid position in the list.",
  "error.audit_target_invalid": "The target id must be a valid id (UUID).",
  "error.search_channel_invalid": "The channel must be web or MCP.",
  "error.audit_event_not_found": "No such audit entry.",

  // Backups and the off-site copy
  "error.offsite_no_target": "There is no active off-site target.",
  "error.secrets_key_missing":
    "KS_SECRETS_KEY is not set in this installation's .env file, so credentials cannot be stored (see README: Backups).",
  "error.notify_url_required": "A webhook URL is required.",
  "error.notify_url_invalid": "The webhook URL must be an http:// or https:// address.",
  "error.notify_event_unknown": "Unknown notification event.",
  "error.notify_threshold_invalid": "A threshold is out of range.",
  "error.notify_no_channel": "There is no webhook to send to.",
  "error.notify_unreadable":
    "The stored webhook cannot be opened. Is KS_SECRETS_KEY the key it was saved with?",
  "error.target_unreadable": "The stored off-site target cannot be read.",
  "error.target_passphrase_immutable":
    "The encryption passphrase cannot be changed: copies already made could no longer be read. Remove the target and add it again to start with a new passphrase.",
  "error.target_folder_invalid": "The folder may only contain letters, digits, spaces and . _ - /",
  "error.target_endpoint_invalid": "The endpoint must look like https://host:port",
  "error.target_bucket_invalid":
    "The bucket name must be 3-63 lowercase letters, digits, dots or hyphens.",
  "error.target_ca_cert_invalid":
    "The CA certificate must be a PEM certificate (-----BEGIN CERTIFICATE-----).",
  "error.target_ca_cert_unreadable": "The CA certificate cannot be read: {detail}",
  "error.target_region_invalid": "The region must not contain spaces or slashes.",
  "error.target_s3_keys_required": "Access key and secret key are required.",
  "error.target_host_invalid": "The host must be a hostname or IP address.",
  "error.target_port_invalid": "The port must be between 1 and 65535.",
  "error.target_user_required": "A user is required.",
  "error.target_host_key_required": "The host key is required: one line from `ssh-keyscan <host>`.",
  "error.target_sftp_secret_required": "A password or a private key is required.",
  "error.target_kind_unknown": 'Unknown target type "{kind}" (s3, sftp).',
  "error.target_passphrase_too_short":
    "The encryption passphrase must be at least {min} characters.",
  "error.not_in_trash": "The document is not in the trash.",
  "error.trash_purge_forbidden":
    "Only admins and supervisors may remove a document from the trash for good.",
  "error.backup_schedule_invalid": "The backup time is not valid: {reason}",
  "error.trash_retention_invalid": "The number of days must be between 0 and {max}.",
  "error.curator_interval_invalid": "The curator interval must be between {min} and {max} hours.",
  "error.curator_filter_invalid": "Unknown kind or severity of a finding.",
  "error.curator_format_invalid": "The format must be json or markdown.",
  "error.curator_mute_invalid": "The mute is not valid: {reason}",
  "error.curator_mute_not_found": "There is no such mute.",
  "error.curator_gap_invalid": "The decision is not valid: {reason}",
  "error.curator_gap_not_found": "There is no decision for this group.",
  "error.nul_character": "The request contains a NUL character (\\u0000), which cannot be stored.",
  "error.server_busy": "Too many large uploads at once. Try again in a moment.",
  "error.invalid_id": "An id in the request is not valid.",
  "error.length_required": "The size of the upload must be declared (Content-Length).",
  "error.notify_mail_host_required": "An SMTP server is required.",
  "error.notify_mail_port_invalid": "The SMTP port must be between 1 and 65535.",
  "error.notify_mail_security_invalid": "The connection must be STARTTLS, TLS or none.",
  "error.notify_mail_from_invalid": "The sender is not a valid e-mail address.",
  "error.notify_mail_to_invalid": "Enter one to ten valid e-mail addresses as recipients.",
  "error.notify_mail_insecure_auth": "A password is not sent over a connection without encryption.",
  "error.notify_no_mail": "No e-mail channel is set up to send to.",
} satisfies Record<string, Message>;
