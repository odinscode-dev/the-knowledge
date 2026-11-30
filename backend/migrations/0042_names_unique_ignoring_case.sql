-- 0042_names_unique_ignoring_case.sql — a group or department name is unique
-- whatever its case.
--
-- `name text unique` compares exactly, so "Vertrieb" and "vertrieb" could both
-- exist, while everything that takes a name from a person or an agent
-- (resolveGroups, resolveDepartment, doclist, the ingest and search department
-- filters) compares case-insensitively. With both present, one reference named
-- both groups, or an arbitrary one of two departments: a document could be filed
-- under, and made visible to, the wrong one.
--
-- An installation that already has such a pair keeps both: the later one gets
-- " (2)" appended (" (3)" ...) before the index is built, so the migration does
-- not stop the server from starting. Nothing is merged or deleted.

begin;

with ranked as (
  select id, row_number() over (partition by lower(name) order by created_at, id) as n
  from public.groups
)
update public.groups g set name = g.name || ' (' || r.n || ')'
from ranked r where g.id = r.id and r.n > 1;

with ranked as (
  select id, row_number() over (partition by lower(name) order by created_at, id) as n
  from public.departments
)
update public.departments d set name = d.name || ' (' || r.n || ')'
from ranked r where d.id = r.id and r.n > 1;

create unique index groups_name_lower_key on public.groups (lower(name));
create unique index departments_name_lower_key on public.departments (lower(name));

commit;
