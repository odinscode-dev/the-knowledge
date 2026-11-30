-- 0006_self_service_display_name.sql — a user may change their own display
-- name without admin involvement (deferred at 0004's writing).
--
-- Not done via an RLS policy: RLS can restrict WHICH ROWS an update touches,
-- but not which COLUMNS — a policy letting a user update their own
-- public.profiles row would just as well let them rewrite their own
-- max_clearance_rank or is_admin, i.e. self-promote to admin. A SECURITY
-- DEFINER function sidesteps that: its body only ever sets display_name, for
-- auth.uid() only, so it cannot be repurposed into anything else regardless
-- of what a caller sends it.

begin;

create function knowledge.update_own_display_name(new_display_name text) returns void
  language sql security definer set search_path = '' as $$
  update public.profiles set display_name = new_display_name where user_id = auth.uid()
$$;

grant execute on function knowledge.update_own_display_name(text) to authenticated;

commit;
