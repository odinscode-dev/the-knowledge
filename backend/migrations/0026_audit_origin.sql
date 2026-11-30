-- 0026_audit_origin.sql — record WHERE a write came from.
--
-- The audit trail named only the account. When someone runs an AI agent on a
-- token, "Alex did it" could mean Alex in the web UI or the agent acting for
-- them — and with several tokens, which one. The origin now travels with the
-- request as a claim in the JWT the backend enters the RLS context with:
--   ks_token_id  present on requests authenticated by a PAT (minted by us in
--                internal/auth, so it cannot be forged; a GoTrue web session
--                never carries it)
--   ks_channel   'system' for server-side bootstrap work (seeding)
-- audit.log_event turns that into channel = 'api' | 'system' | 'web' and
-- snapshots the token's label, exactly like actor_name: the row keeps reading
-- correctly after the token is deleted. token_id is deliberately not a foreign
-- key for the same reason.
--
-- Rows written before this migration have channel NULL — the origin was never
-- recorded and cannot be reconstructed honestly.

begin;

alter table audit.event
  add column channel     text check (channel in ('web', 'api', 'system')),
  add column token_id    uuid,
  add column token_label text;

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

  insert into audit.event (supabase_user_id, actor_name, target_type, target_id, action, detail,
                           channel, token_id, token_label)
  values (
    uid,
    coalesce(
      nullif((select p.display_name from public.profiles p where p.user_id = uid), ''),
      (select p.email from public.profiles p where p.user_id = uid),
      uid::text,
      ''
    ),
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
