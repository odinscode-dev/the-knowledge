-- 0063_ssh_secrets.sql — SSH keys in the secret store.
--
-- A secret of kind 'ssh' holds a private key; the agent names it with a host and a
-- command, and the backend runs the command over SSH with the key (ssh_with_secret),
-- like call_with_secret does with an HTTP header (0059). For such a secret
-- inject_kind is 'ssh' and inject_name is the login user.
--
-- host_keys remembers each host's public key from the first connection
-- ({"host:port": "ssh-ed25519 AAAA…"}); a later connection to a host that shows
-- another key is refused, as plain SSH does with known_hosts.

begin;

alter table public.agent_secrets drop constraint agent_secrets_inject_kind_check;
alter table public.agent_secrets add constraint agent_secrets_inject_kind_check
  check (inject_kind in ('header', 'query', 'ssh'));

alter table public.agent_secrets add column host_keys jsonb not null default '{}'::jsonb;

grant update (host_keys) on public.agent_secrets to authenticated;

commit;
