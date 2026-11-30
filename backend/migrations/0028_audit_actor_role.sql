-- 0028_audit_actor_role.sql — snapshot the actor's account type in the audit
-- trail (audit view improvements).
--
-- The audit view colours a person by account type (admin/supervisor/user…),
-- like the user management does. The role is snapshotted at write time, the
-- same way actor_name is: it answers "what was this person allowed to do WHEN
-- they did it", and it survives the account being changed or deleted. Rows
-- written before this migration have actor_role NULL; the read side falls back
-- to the person's current role for those.

begin;

alter table audit.event
  add column actor_role text check (actor_role in ('admin', 'supervisor', 'user1', 'user2'));

create or replace function audit.log_event(
  p_target_type text,
  p_target_id   uuid,
  p_action      text,
  p_detail      jsonb
) returns void
  language plpgsql security definer set search_path = '' as $$
declare
  uid       uuid  := auth.uid();
  claims    jsonb := coalesce(nullif(current_setting('request.jwt.claims', true), '')::jsonb, '{}'::jsonb);
  tok       uuid  := nullif(claims ->> 'ks_token_id', '')::uuid;
  origin    text;
  tok_label text;
begin
  if tok is not null then
    origin := 'api';
    tok_label := coalesce((select t.label from auth_admin.mcp_tokens t where t.id = tok), '');
  elsif claims ->> 'ks_channel' = 'system' then
    origin := 'system';
  elsif uid is not null then
    origin := 'web';
  end if;

  insert into audit.event (supabase_user_id, actor_name, actor_role, target_type, target_id, action, detail,
                           channel, token_id, token_label)
  values (
    uid,
    coalesce(
      nullif((select p.display_name from public.profiles p where p.user_id = uid), ''),
      (select p.email from public.profiles p where p.user_id = uid),
      uid::text,
      ''
    ),
    (select p.role from public.profiles p where p.user_id = uid),
    p_target_type,
    p_target_id,
    p_action,
    coalesce(p_detail, '{}'::jsonb),
    origin,
    tok,
    tok_label
  );
end;
$$;

commit;
