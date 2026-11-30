-- 0057_token_trusted_write.sql — a token may save knowledge without asking.
--
-- The write tools ask the agent to get the user's go-ahead before storing
-- (preflight.user_confirmed). For a person who works with one agent all day that is a
-- question per document, and it made saving slow. A token marked trusted_write lets
-- its agent store directly; the write is audited as always, and with approval
-- required a document of a user1/user2 account still waits for an admin.
--
-- Only a person signed in to the web interface can set the mark (internal/httpapi
-- tokens.go): an agent must not be able to grant its own token this.
--
-- Expand only: the version before this migration ignores the column.

begin;

alter table auth_admin.mcp_tokens
  add column trusted_write boolean not null default false;

comment on column auth_admin.mcp_tokens.trusted_write is
  'The agent using this token may store knowledge without asking the user first. Set only from a web session.';

commit;
