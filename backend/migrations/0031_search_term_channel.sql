-- 0031_search_term_channel.sql — search statistics by origin.
--
-- Until now only searches from the web interface were counted. Agent searches
-- over MCP are counted too, but apart: an agent sends whole sentences, which
-- would bury what people search for if the two were added together. So every
-- counter row belongs to a channel, part of the key. The rows that exist are
-- all web searches (the default). Still nothing here knows who searched.

begin;

alter table auth_admin.search_term_daily
  add column channel text not null default 'web'
  check (channel in ('web', 'mcp'));

alter table auth_admin.search_term_daily drop constraint search_term_daily_pkey;
alter table auth_admin.search_term_daily add primary key (day, term, channel);

commit;
