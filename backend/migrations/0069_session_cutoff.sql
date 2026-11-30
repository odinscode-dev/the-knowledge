-- 0069_session_cutoff.sql — end signed-in browsers at once, not when their token expires.
--
-- A web session's access token is a JWT the backend checks by its signature alone.
-- Logging out or an admin's password reset revoked the refresh tokens in GoTrue, but
-- an access token already handed out kept working until it expired (about an hour):
-- enough for whoever held a stolen session cookie. sessions_valid_after is the moment
-- before which no access token of this person counts any more; the backend compares
-- it with the token's iat on every request (auth.AuthenticateSession).
--
-- Written by the backend on its own connection (ks_app) at logout and password reset;
-- no grant to signed-in users.

begin;

alter table public.profiles add column sessions_valid_after timestamptz;

comment on column public.profiles.sessions_valid_after is
  'Web session tokens issued at or before this moment are no longer accepted (logout, password reset).';

grant update (sessions_valid_after) on public.profiles to ks_app;

commit;
