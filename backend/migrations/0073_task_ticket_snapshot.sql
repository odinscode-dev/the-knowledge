begin;

alter table public.task_items
  add column ticket_updated_ms bigint,
  add column ticket_summary text not null default '',
  add column ticket_state text not null default '';

commit;
