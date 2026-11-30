-- 0070_task_list_workflow.sql — structured task gates and dependency support.
begin;

alter table public.task_items add column if not exists depends_on int[] not null default '{}';
alter table public.task_items add column if not exists criteria text[] not null default '{}';
alter table public.task_items add column if not exists checks text[] not null default '{}';

commit;
