// What the backend answers with for a document's versions and relations.

import * as v from "valibot";

/**
 * One archived, superseded state of a document. The list carries no text; fetching the single
 * version does.
 */
export const documentVersionSchema = v.object({
  version_number: v.number(),
  title: v.string(),
  content_type: v.optional(v.string()),
  text: v.optional(v.string()),
  // The text was put together from the version's passages and may repeat where they overlapped.
  text_is_approximate: v.boolean(),
  chunk_count: v.number(),
  changed_by_name: v.optional(v.string()),
  superseded_at: v.string(),
});
export type DocumentVersion = v.InferOutput<typeof documentVersionSchema>;

/**
 * One end of a relation; `document_id` is set when the end is a document, whose name is then its
 * current title.
 */
export const relationEndSchema = v.object({
  name: v.string(),
  type: v.string(),
  document_id: v.optional(v.string()),
});
export type RelationEnd = v.InferOutput<typeof relationEndSchema>;

/**
 * One relation of a document, stated by the document itself or by another document about it. Only
 * relations whose documents the caller may all see.
 */
export const documentRelationSchema = v.object({
  from: relationEndSchema,
  type: v.string(),
  to: relationEndSchema,
  document_id: v.string(),
  document_title: v.string(),
});
export type DocumentRelation = v.InferOutput<typeof documentRelationSchema>;
