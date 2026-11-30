-- 0016_graph_enrichment_status.sql — make GraphRAG enrichment failure visible
-- instead of log-only.
--
-- Before this migration, Ingest()/Update() ran entity/relation extraction
-- "best effort": a failure (missing/invalid ANTHROPIC_API_KEY, a Claude rate
-- limit, the graph-db sidecar unreachable) was logged and nothing else — the
-- document looked completely normal everywhere a caller could check. Update()
-- additionally called graph.DeleteDocument unconditionally BEFORE attempting
-- the new extraction, so a failed re-extraction after a correction could
-- silently turn "has graph data" into "has none" with no warning at all.
--
-- documents.graph_status makes the outcome of the last enrichment attempt a
-- queryable fact, not something only visible in a log line nobody routinely
-- reads:
--   'disabled' — nothing was attempted, because GraphRAG isn't configured for
--                this write (no graph database at all, or no ANTHROPIC_API_KEY
--                and no caller-supplied entities/relations to store directly).
--                The default: existing rows never had extraction attempted
--                under the old best-effort code either, so labeling them
--                anything else would be a lie.
--   'ok'       — the last attempt (successfully) resolved entities/relations,
--                including a legitimate "found none" outcome.
--   'failed'   — the last attempt errored; graph_status_detail carries the
--                message (the SAME text a caller already sees back at
--                ingest/update time — see ingest.enrichGraph — not a new,
--                separate error only visible here).
--
-- See internal/ingest's enrichGraph/recordGraphOutcome for where this gets
-- set, and the new POST .../documents/{id}/graph-enrich endpoint for how a
-- 'failed' or 'disabled' (once ANTHROPIC_API_KEY is added later) document
-- gets retried without resupplying its content — reusing documents.text
-- (migration 0015).

begin;

alter table public.documents add column graph_status text not null default 'disabled'
  check (graph_status in ('disabled', 'ok', 'failed'));
alter table public.documents add column graph_status_detail text;
alter table public.documents add column graph_checked_at timestamptz;

create index documents_graph_status_idx on public.documents (graph_status);

commit;
