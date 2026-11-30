-- 0033_document_invalidation.sql — when, by whom and why a document was marked
-- invalid by hand.
--
-- A document can be invalidated and reinstated. The reason and the moment
-- lived only in the audit trail, which no ordinary reader may read, so a list
-- of the documents that no longer apply could not say why or since when. They
-- belong to the document: they are what a reader of that list needs, and they
-- are true only while the document is invalid.
--
-- The application sets the three columns when valid turns false and clears
-- them when it turns true (internal/ingest SetValidity). A document invalidated
-- before this migration (only possible by creating it with valid = false) has
-- them empty: nobody recorded when or why, and that is not invented here.

begin;

alter table public.documents
  add column invalidated_at      timestamptz,
  add column invalidated_by_name text,
  add column invalidated_reason  text;

comment on column public.documents.invalidated_at is
  'When the document was marked invalid by hand; null while valid (or if it was never recorded).';
comment on column public.documents.invalidated_by_name is
  'Display name of who marked it invalid, as it was then.';
comment on column public.documents.invalidated_reason is
  'The reason given when it was marked invalid, if any.';

commit;
