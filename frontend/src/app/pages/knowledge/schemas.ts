// What the backend answers with for documents, search, departments and groups. The types the
// pages use are derived from these schemas, so what is checked and what is typed cannot drift.

import * as v from "valibot";
import { DEFAULT_LANGUAGE, LANGUAGES } from "../../i18n/languages";
import { pickOneOf } from "../../lib/guards";
import { list, maybe } from "../../lib/schemas";

const graphStatus = v.picklist(["disabled", "ok", "failed"]);

/**
 * One retrieved chunk with its document's citation metadata, the shape the backend's hybrid
 * search returns.
 */
export const searchResultSchema = v.object({
  document_id: v.string(),
  chunk_index: v.number(),
  content: v.string(),
  score: v.number(),
  // True when the query was a bare document ID rather than a ranked search: the score is then a
  // meaningless constant, not a relevance signal, and must not be displayed as one.
  matched_by_id: v.optional(v.boolean()),
  // Raw pgvector cosine distance to the query, when this passage was found by the vector arm
  // (absent for an FTS-only match). Lower is closer.
  vector_distance: maybe(v.number()),
  title: v.string(),
  // False for a draft awaiting approval. Only the creator and admin/supervisor see it at all
  // until approved.
  approved: v.boolean(),
  // A draft an admin/supervisor rejected, with the reason.
  rejected: v.optional(v.boolean()),
  rejected_reason: maybe(v.string()),
  valid: v.boolean(),
  // The document's own expiry (absent/null = never expires); `expired` is true once it has passed.
  valid_until: maybe(v.string()),
  expired: v.boolean(),
  created_by_name: maybe(v.string()),
  approved_by_name: maybe(v.string()),
  storage_path: maybe(v.string()),
  storage_content_type: maybe(v.string()),
  // Non-null means a rendered PDF preview exists. Only its presence matters here.
  storage_preview_path: maybe(v.string()),
  // The caller-declared logical content type, independent of any stored file.
  content_type: maybe(v.string()),
  // Outcome of the last GraphRAG enrichment attempt.
  graph_status: graphStatus,
  graph_status_detail: maybe(v.string()),
  // Book and printed pages of the passage, when known.
  source: v.optional(
    v.object({
      book: v.optional(v.string()),
      edition: v.optional(v.string()),
      page_from: v.optional(v.number()),
      page_to: v.optional(v.number()),
    }),
  ),
});
export type SearchResult = v.InferOutput<typeof searchResultSchema>;

export const searchResponseSchema = v.object({
  results: list(searchResultSchema),
  truncated: v.boolean(),
});

/** One past search of the caller, newest first. */
export const searchHistoryEntrySchema = v.object({
  id: v.string(),
  query: v.string(),
  hit_count: v.number(),
  searched_at: v.string(),
});
export type SearchHistoryEntry = v.InferOutput<typeof searchHistoryEntrySchema>;

/**
 * One department. `system_slug` is "public"/"orphan" for the two reserved ones, "" for a normal
 * department; `status` is "pending" (a user1's, awaiting approval) or "approved".
 */
export const departmentSchema = v.object({
  id: v.string(),
  name: v.string(),
  description: v.string(),
  system_slug: v.string(),
  status: v.picklist(["pending", "approved"]),
  document_count: v.number(),
  group_count: v.number(),
  created_at: v.string(),
  updated_at: v.string(),
});
export type Department = v.InferOutput<typeof departmentSchema>;

/** One group that has access to a department. */
export const attachedGroupSchema = v.object({ id: v.string(), name: v.string() });
export type AttachedGroup = v.InferOutput<typeof attachedGroupSchema>;

/** A department a specific document is filed under, only the ones the caller may see. */
export const documentDepartmentRefSchema = v.object({
  id: v.string(),
  name: v.string(),
  system_slug: v.string(),
});
export type DocumentDepartmentRef = v.InferOutput<typeof documentDepartmentRefSchema>;

/** One row of the document list. */
export const documentListRowSchema = v.object({
  document_id: v.string(),
  title: v.string(),
  departments: list(v.object({ id: v.string(), name: v.string() })),
  approved: v.boolean(),
  // A draft an admin/supervisor rejected awaits a revision, which puts it back to waiting.
  rejected: v.boolean(),
  rejected_at: maybe(v.string()),
  rejected_by_name: maybe(v.string()),
  rejected_reason: maybe(v.string()),
  valid: v.boolean(),
  expired: v.boolean(),
  chunk_count: v.number(),
  created_at: v.string(),
  updated_at: v.string(),
  // The expiry, and when the document was marked invalid by hand: when, by whom and why.
  valid_until: maybe(v.string()),
  invalidated_at: maybe(v.string()),
  invalidated_by_name: maybe(v.string()),
  invalidated_reason: maybe(v.string()),
});
export type DocumentListRow = v.InferOutput<typeof documentListRowSchema>;

export const documentListPageSchema = v.object({
  documents: list(documentListRowSchema),
  // All documents matching the filters, not only this page.
  total: v.number(),
  // Empty on the last page.
  next_cursor: v.string(),
});
export type DocumentListPage = v.InferOutput<typeof documentListPageSchema>;

/** Which actions on one document the caller may take. */
export const documentPermissionsSchema = v.object({
  edit: v.boolean(),
  approve: v.boolean(),
  reject: v.boolean(),
  purge_versions: v.boolean(),
});
export type DocumentPermissions = v.InferOutput<typeof documentPermissionsSchema>;

/**
 * One whole document with its record: the same fields as a list row, plus the stored text (null
 * for documents stored before raw texts were kept) and every chunk in order.
 */
export const documentDetailSchema = v.object({
  ...documentListRowSchema.entries,
  content_type: v.optional(v.string()),
  valid_from: maybe(v.string()),
  created_by_name: maybe(v.string()),
  approved_by_name: maybe(v.string()),
  storage_path: maybe(v.string()),
  storage_content_type: maybe(v.string()),
  storage_preview_path: maybe(v.string()),
  graph_status: graphStatus,
  graph_status_detail: maybe(v.string()),
  // The highest version number ever archived; the live document is the next one.
  version_counter: v.optional(v.number(), 0),
  text: v.nullable(v.string()),
  // The book the document was taken from.
  book: v.optional(v.object({ title: v.string(), edition: v.string() })),
  // Each passage's printed pages, from the page markers in the text.
  chunks: list(
    v.object({
      chunk_index: v.number(),
      content: v.string(),
      page_from: v.optional(v.number()),
      page_to: v.optional(v.number()),
    }),
  ),
  // What the caller may do with this document, decided by the server with the same rules the
  // row-level security enforces.
  permissions: documentPermissionsSchema,
});
export type DocumentDetail = v.InferOutput<typeof documentDetailSchema>;

/** A document sitting in the reserved "orphan" department (admin/supervisor only). */
export const orphanedDocumentSchema = v.object({
  document_id: v.string(),
  title: v.string(),
  created_by_name: v.string(),
});
export type OrphanedDocument = v.InferOutput<typeof orphanedDocumentSchema>;

/** One file attached to a document: an original source kept alongside it. */
export const attachmentSchema = v.object({
  id: v.string(),
  document_id: v.string(),
  filename: v.string(),
  content_type: v.string(),
  size_bytes: v.number(),
  created_by_name: v.optional(v.string()),
  created_at: v.string(),
});
export type Attachment = v.InferOutput<typeof attachmentSchema>;

/** A group whose members gain access to the departments it is attached to. */
export const groupSchema = v.object({
  id: v.string(),
  name: v.string(),
  description: v.string(),
  member_count: v.number(),
  created_at: v.string(),
  updated_at: v.string(),
});
export type Group = v.InferOutput<typeof groupSchema>;

/** The ingest response. `status` is "approved" or "pending" (waiting for approval). */
export const uploadResultSchema = v.object({
  document_id: v.string(),
  chunks: v.number(),
  status: v.string(),
});
export type UploadResult = v.InferOutput<typeof uploadResultSchema>;

/** Installation-wide settings. `company_name` is "" when unset. */
export const appSettingsSchema = v.object({
  approval_required: v.boolean(),
  company_name: v.string(),
  trash_retention_days: v.number(),
  // When the daily backup runs (HH:MM and an IANA time zone); "" = what the .env says.
  backup_at: v.string(),
  backup_timezone: v.string(),
  // Whether the curator checks the corpus and shows its findings, and every how many hours.
  curator_enabled: v.boolean(),
  curator_interval_hours: v.number(),
  // A language this interface does not offer reads as the default one.
  default_language: v.pipe(
    v.string(),
    v.transform((language) => pickOneOf(LANGUAGES, language) ?? DEFAULT_LANGUAGE),
  ),
});
export type AppSettings = v.InferOutput<typeof appSettingsSchema>;
