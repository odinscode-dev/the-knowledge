-- 0025_token_scopes.sql — per-token read/write scopes.
--
-- auth_admin.mcp_tokens.scopes has existed since 0001 but was never read or
-- written by any code, so every token has always been unrestricted. It now
-- carries meaning: NULL = unrestricted (all existing tokens, and every token
-- created without an explicit restriction), otherwise the subset of
-- {'read','write'} the token may use. The check keeps garbage out and forbids
-- an empty array (a token that can do nothing is a mistake, not a setting).

begin;

-- Never read before, so nothing was ever restricted by these values; resetting
-- any invalid leftovers to NULL preserves today's behaviour (unrestricted).
update auth_admin.mcp_tokens
   set scopes = null
 where scopes is not null
   and (cardinality(scopes) = 0 or not (scopes <@ array['read', 'write']::text[]));

alter table auth_admin.mcp_tokens
  add constraint mcp_tokens_scopes_valid
  check (scopes is null or (cardinality(scopes) >= 1 and scopes <@ array['read', 'write']::text[]));

comment on column auth_admin.mcp_tokens.scopes is
  'NULL = unrestricted. Otherwise a non-empty subset of {read, write}, enforced in the Go layer (internal/httpapi/scope.go), not by RLS.';

commit;
