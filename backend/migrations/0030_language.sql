-- 0030_language.sql — interface language.
--
-- Two levels: the admin sets the installation's default language
-- (app_settings.default_language), and a person may pick their own
-- (profiles.language; NULL = follow the default). The list of languages is
-- kept in one place per layer (internal/httpapi/language.go, frontend
-- src/i18n) and mirrored in the checks below, so a stray value cannot get in.

begin;

alter table public.app_settings
  add column default_language text not null default 'en'
  check (default_language in ('en', 'de', 'es'));

alter table public.profiles
  add column language text
  check (language is null or language in ('en', 'de', 'es'));

-- Own language only, like update_own_display_name (0006): SECURITY DEFINER,
-- touches nothing but the caller's own row, cannot reach role or anything else.
-- An empty string clears the choice (back to following the default).
create function knowledge.update_own_language(new_language text) returns void
  language sql security definer set search_path = '' as $$
  update public.profiles set language = nullif(new_language, '') where user_id = auth.uid()
$$;

grant execute on function knowledge.update_own_language(text) to authenticated;

commit;
