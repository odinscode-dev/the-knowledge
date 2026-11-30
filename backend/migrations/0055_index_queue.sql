-- 0055_index_queue.sql — embedding and graph links from a background queue.
--
-- Until now add_knowledge/update_knowledge embedded every chunk and wrote the graph
-- before they answered: a long document kept the agent waiting for minutes on a CPU
-- embedding service. Now the write stores the document and its chunks (embedding null)
-- and queues one job; a worker inside the backend embeds the chunks and writes the
-- graph afterwards. Until then the document is found by full text and by id: the search
-- function, the shadow query and the curator already skip chunks without a vector
-- (`embedding is not null`), and the HNSW index does not hold null vectors.
--
-- Expand only, so the version before this migration keeps working on the migrated
-- database: two columns with defaults and a new table it does not know.
--
-- QUEUE. One row per document (the primary key): a newer write of the same document
-- replaces the pending job instead of queueing a second one, and bumps `generation`. The
-- worker remembers the generation it claimed and writes vectors and the graph outcome
-- only while it still matches, under a row lock on the job; a superseded run changes
-- nothing. The update that superseded it deleted the old chunks in the same transaction,
-- so a vector computed from old text can never land next to new text.
--
-- Rows survive a restart. A failure keeps the row, counts the attempt, records the error
-- and moves next_attempt_at (backoff); a document is never dropped from the queue
-- because the embedding service was down. claimed_at is the worker's lease: a crashed
-- run's claim expires, and the backend clears all claims when it starts (one backend per
-- database, as everywhere in TK).
--
-- IDENTITY. The job is queued in the writer's own transaction through
-- knowledge.enqueue_index (security definer, gated by can_write_document like the write
-- itself), so the job and the chunks commit or roll back together. The worker runs on
-- ks_app's own connection without a user: it reads the job table directly (RLS on, no
-- policy: deny-all to `authenticated`), reads the text of the chunks still waiting for a
-- vector through knowledge.index_pending_chunks (ks_app only — the one exception to
-- 0034's "never the text", bounded to queued documents, because embedding needs the
-- text), and may write exactly the vector and the status columns, nothing else.

begin;

-- Where a document stands in the search index: indexing (queued or being embedded;
-- index_status_detail carries the last error while it retries), ready (every chunk has
-- its vector) or failed (a chunk the embedding service refuses for good, e.g. too many
-- tokens: still found by full text, a new write queues it again).
alter table public.documents add column index_status text not null default 'ready'
  check (index_status in ('indexing', 'ready', 'failed'));
alter table public.documents add column index_status_detail text;

create table knowledge.index_job (
  document_id     uuid primary key references public.documents(id) on delete cascade,
  generation      bigint not null default 1,
  -- The caller's own extraction ({"entities": [...], "relations": [...]}), or null when
  -- the write brought none (a web edit, a restore, the seeds). replace_graph: the write
  -- was an edit, so the document's previous edges give way to the new ones.
  graph           jsonb,
  replace_graph   boolean not null default false,
  graph_done      boolean not null default false,
  attempts        int not null default 0 check (attempts >= 0),
  graph_attempts  int not null default 0 check (graph_attempts >= 0),
  next_attempt_at timestamptz not null default now(),
  claimed_at      timestamptz,
  last_error      text,
  created_at      timestamptz not null default now(),
  updated_at      timestamptz not null default now()
);
create index index_job_due_idx on knowledge.index_job (next_attempt_at) where claimed_at is null;

alter table knowledge.index_job enable row level security;  -- no policy = deny all

grant select, insert, update, delete on knowledge.index_job to ks_app;

-- The worker writes the vector of a chunk by its id and the outcome on the document.
grant select (id, document_id) on public.document_chunks to ks_app;
grant update (embedding) on public.document_chunks to ks_app;
grant update (index_status, index_status_detail, graph_status, graph_status_detail, graph_checked_at)
  on public.documents to ks_app;

-- knowledge.enqueue_index: queue (or supersede) the job of one document, inside the
-- writer's transaction. A write without an extraction of its own keeps the extraction of
-- a pending job that has not reached the graph yet — the agent's entities must not be
-- lost because a person corrected a typo a second later; the document's title is read
-- when the job runs, so the rename is never lost either.
create or replace function knowledge.enqueue_index(p_document uuid, p_graph jsonb, p_replace_graph boolean)
  returns bigint
  language plpgsql security definer set search_path = '' as $$
declare
  v_generation bigint;
begin
  if not knowledge.can_write_document(p_document) then
    raise exception 'not allowed to index this document' using errcode = '42501';
  end if;

  insert into knowledge.index_job as j (document_id, graph, replace_graph)
  values (p_document, p_graph, p_replace_graph)
  on conflict (document_id) do update set
    generation      = j.generation + 1,
    graph           = coalesce(excluded.graph, case when not j.graph_done then j.graph end),
    replace_graph   = excluded.replace_graph or (not j.graph_done and j.replace_graph),
    graph_done      = false,
    attempts        = 0,
    graph_attempts  = 0,
    next_attempt_at = now(),
    claimed_at      = null,
    last_error      = null,
    updated_at      = now()
  returning generation into v_generation;

  update public.documents
  set index_status = 'indexing', index_status_detail = null
  where id = p_document;

  return v_generation;
end;
$$;
revoke all on function knowledge.enqueue_index(uuid, jsonb, boolean) from public;
grant execute on function knowledge.enqueue_index(uuid, jsonb, boolean) to authenticated;

-- knowledge.index_pending_chunks: the chunks of a queued document that still have no
-- vector, in order. Nothing for a document without a job.
create or replace function knowledge.index_pending_chunks(p_document uuid)
  returns table (id uuid, chunk_index int, content text)
  language sql stable security definer set search_path = '' as $$
  select c.id, c.chunk_index, c.content
  from public.document_chunks c
  where c.document_id = p_document
    and c.embedding is null
    and exists (select 1 from knowledge.index_job j where j.document_id = p_document)
  order by c.chunk_index
$$;
revoke all on function knowledge.index_pending_chunks(uuid) from public;
grant execute on function knowledge.index_pending_chunks(uuid) to ks_app;

commit;
