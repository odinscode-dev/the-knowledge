-- 0004_admin_management.sql — admin write access for users, groups and
-- memberships, plus a denormalized email on profiles.
--
-- Read access to these tables already existed (migration 0001:
-- profiles_read_self_or_admin, groups_read, memberships_read_self_or_admin).
-- What was missing was any way to WRITE them: `authenticated` only had
-- SELECT, and no INSERT/UPDATE/DELETE policy existed at all — so even an
-- admin could not create a group or add a membership. This adds exactly
-- that, admin-gated, mirroring the per-command policy style documents
-- already uses (documents_insert/_update/_delete) rather than one
-- broad "for all" policy.
--
-- profiles.email is a deliberate denormalization: auth.users belongs to
-- GoTrue, not to this schema, and there is no trigger syncing it — adding
-- one is a later step. The backend sets this column ONCE, when IT creates
-- the user (POST /api/v1/users calls GoTrue's admin API, then inserts this
-- row) — see internal/httpapi/admin_users.go. It can go stale if a user's
-- email is ever changed directly via GoTrue rather than through this app;
-- accepted for v1.
--
-- Scope note: this migration does NOT add self-service profile editing
-- (a user changing their own display name) or user deletion — both
-- deliberately deferred. Deleting a GoTrue user is a harder, less reversible
-- action (documents.owner_user_id has no ON DELETE clause, so a user who
-- authored documents could not simply be deleted without deciding what
-- happens to those documents first) and was left out rather than guessed at.

begin;

alter table public.profiles add column email text;

-- ---------------------------------------------------------------------------
-- groups: admin creates/renames/deletes. Read stays open to all authenticated
-- (groups_read, migration 0001) — these policies only add write.
-- ---------------------------------------------------------------------------
create policy groups_insert on public.groups
  for insert to authenticated with check (knowledge.is_admin());

create policy groups_update on public.groups
  for update to authenticated using (knowledge.is_admin()) with check (knowledge.is_admin());

create policy groups_delete on public.groups
  for delete to authenticated using (knowledge.is_admin());

-- ---------------------------------------------------------------------------
-- profiles: admin manages clearance, admin flag, display name and (for a
-- newly-provisioned user) email. No self-service update policy yet.
-- ---------------------------------------------------------------------------
create policy profiles_insert_admin on public.profiles
  for insert to authenticated with check (knowledge.is_admin());

create policy profiles_update_admin on public.profiles
  for update to authenticated using (knowledge.is_admin()) with check (knowledge.is_admin());

-- ---------------------------------------------------------------------------
-- memberships: admin assigns/changes/removes group membership + role.
-- ---------------------------------------------------------------------------
create policy memberships_insert_admin on public.memberships
  for insert to authenticated with check (knowledge.is_admin());

create policy memberships_update_admin on public.memberships
  for update to authenticated using (knowledge.is_admin()) with check (knowledge.is_admin());

create policy memberships_delete_admin on public.memberships
  for delete to authenticated using (knowledge.is_admin());

-- ---------------------------------------------------------------------------
-- Grants: only SELECT existed on these three tables (migration 0001). RLS
-- above decides WHO, but the grant must exist at all for the command to even
-- be considered.
-- ---------------------------------------------------------------------------
grant insert, update, delete on public.groups to authenticated;
grant insert, update on public.profiles to authenticated;
grant insert, update, delete on public.memberships to authenticated;

commit;
