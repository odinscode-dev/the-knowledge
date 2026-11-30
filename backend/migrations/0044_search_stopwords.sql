-- 0044_search_stopwords.sql — stop words in the full-text arm of the search
-- .
--
-- A query word like "die" matches 274,908 of 508,338 chunks (50,005 documents):
-- every match is ranked and counted and the sort goes to disk, 1.05 s for an
-- administrator and 0.6 s for a user who sees 26 %. The search is not wrong,
-- the number of matches is the limit.
--
-- DECISION (stable one, no question asked): words with no meaning of their own
-- are removed from the QUERY, not from the index. The stored tsvector stays
-- 'simple' (no rewrite of 500,000 rows and a 4 GB index; a phrase such as
-- "to be or not to be" is still in the text), and the query side drops the
-- words of the German, English and Spanish stop lists. A query that is only stop
-- words has no full-text arm any more (the vector arm still answers it); a query
-- with other words matches on those, so "die Pflanze" is searched as "pflanze".
-- Phrases and exclusions of websearch syntax keep their form: the stop word
-- leaves the phrase ("die Pflanze" <-> ...) or the exclusion (-die) as a term.
--
-- The lists are those PostgreSQL ships in tsearch_data (Snowball, BSD
-- licence); the union is used for every instance because the language of a
-- document is not recorded. Both functions that ran the query
-- (knowledge.search_chunks, knowledge.hidden_hits) take the prepared tsquery
-- once instead of parsing the text twice.

begin;

create table if not exists knowledge.stopwords (
  word text primary key
);
revoke all on knowledge.stopwords from public;

insert into knowledge.stopwords (word) values
  ('a'),
  ('aber'),
  ('about'),
  ('above'),
  ('after'),
  ('again'),
  ('against'),
  ('al'),
  ('algo'),
  ('algunas'),
  ('algunos'),
  ('all'),
  ('alle'),
  ('allem'),
  ('allen'),
  ('aller'),
  ('alles'),
  ('als'),
  ('also'),
  ('am'),
  ('an'),
  ('and'),
  ('ander'),
  ('andere'),
  ('anderem'),
  ('anderen'),
  ('anderer'),
  ('anderes'),
  ('anderm'),
  ('andern'),
  ('anderr'),
  ('anders'),
  ('ante'),
  ('antes'),
  ('any'),
  ('are'),
  ('as'),
  ('at'),
  ('auch'),
  ('auf'),
  ('aus'),
  ('be'),
  ('because'),
  ('been'),
  ('before'),
  ('bei'),
  ('being'),
  ('below'),
  ('between'),
  ('bin'),
  ('bis'),
  ('bist'),
  ('both'),
  ('but'),
  ('by'),
  ('can'),
  ('como'),
  ('con'),
  ('contra'),
  ('cual'),
  ('cuando'),
  ('da'),
  ('damit'),
  ('dann'),
  ('das'),
  ('daß'),
  ('dasselbe'),
  ('dazu'),
  ('de'),
  ('dein'),
  ('deine'),
  ('deinem'),
  ('deinen'),
  ('deiner'),
  ('deines'),
  ('del'),
  ('dem'),
  ('demselben'),
  ('den'),
  ('denn'),
  ('denselben'),
  ('der'),
  ('derer'),
  ('derselbe'),
  ('derselben'),
  ('des'),
  ('desde'),
  ('desselben'),
  ('dessen'),
  ('dich'),
  ('did'),
  ('die'),
  ('dies'),
  ('diese'),
  ('dieselbe'),
  ('dieselben'),
  ('diesem'),
  ('diesen'),
  ('dieser'),
  ('dieses'),
  ('dir'),
  ('do'),
  ('doch'),
  ('does'),
  ('doing'),
  ('don'),
  ('donde'),
  ('dort'),
  ('down'),
  ('du'),
  ('durante'),
  ('durch'),
  ('during'),
  ('e'),
  ('each'),
  ('ein'),
  ('eine'),
  ('einem'),
  ('einen'),
  ('einer'),
  ('eines'),
  ('einig'),
  ('einige'),
  ('einigem'),
  ('einigen'),
  ('einiger'),
  ('einiges'),
  ('einmal'),
  ('el'),
  ('él'),
  ('ella'),
  ('ellas'),
  ('ellos'),
  ('en'),
  ('entre'),
  ('er'),
  ('era'),
  ('erais'),
  ('éramos'),
  ('eran'),
  ('eras'),
  ('eres'),
  ('es'),
  ('esa'),
  ('esas'),
  ('ese'),
  ('eso'),
  ('esos'),
  ('esta'),
  ('está'),
  ('estaba'),
  ('estabais'),
  ('estábamos'),
  ('estaban'),
  ('estabas'),
  ('estad'),
  ('estada'),
  ('estadas'),
  ('estado'),
  ('estados'),
  ('estáis'),
  ('estamos'),
  ('están'),
  ('estando'),
  ('estar'),
  ('estará'),
  ('estarán'),
  ('estarás'),
  ('estaré'),
  ('estaréis'),
  ('estaremos'),
  ('estaría'),
  ('estaríais'),
  ('estaríamos'),
  ('estarían'),
  ('estarías'),
  ('estas'),
  ('estás'),
  ('este'),
  ('esté'),
  ('estéis'),
  ('estemos'),
  ('estén'),
  ('estés'),
  ('esto'),
  ('estos'),
  ('estoy'),
  ('estuve'),
  ('estuviera'),
  ('estuvierais'),
  ('estuviéramos'),
  ('estuvieran'),
  ('estuvieras'),
  ('estuvieron'),
  ('estuviese'),
  ('estuvieseis'),
  ('estuviésemos'),
  ('estuviesen'),
  ('estuvieses'),
  ('estuvimos'),
  ('estuviste'),
  ('estuvisteis'),
  ('estuvo'),
  ('etwas'),
  ('euch'),
  ('euer'),
  ('eure'),
  ('eurem'),
  ('euren'),
  ('eurer'),
  ('eures'),
  ('few'),
  ('for'),
  ('from'),
  ('fue'),
  ('fuera'),
  ('fuerais'),
  ('fuéramos'),
  ('fueran'),
  ('fueras'),
  ('fueron'),
  ('fuese'),
  ('fueseis'),
  ('fuésemos'),
  ('fuesen'),
  ('fueses'),
  ('fui'),
  ('fuimos'),
  ('fuiste'),
  ('fuisteis'),
  ('für'),
  ('further'),
  ('gegen'),
  ('gewesen'),
  ('ha'),
  ('hab'),
  ('habe'),
  ('habéis'),
  ('haben'),
  ('había'),
  ('habíais'),
  ('habíamos'),
  ('habían'),
  ('habías'),
  ('habida'),
  ('habidas'),
  ('habido'),
  ('habidos'),
  ('habiendo'),
  ('habrá'),
  ('habrán'),
  ('habrás'),
  ('habré'),
  ('habréis'),
  ('habremos'),
  ('habría'),
  ('habríais'),
  ('habríamos'),
  ('habrían'),
  ('habrías'),
  ('had'),
  ('han'),
  ('has'),
  ('hasta'),
  ('hat'),
  ('hatte'),
  ('hatten'),
  ('have'),
  ('having'),
  ('hay'),
  ('haya'),
  ('hayáis'),
  ('hayamos'),
  ('hayan'),
  ('hayas'),
  ('he'),
  ('hemos'),
  ('her'),
  ('here'),
  ('hers'),
  ('herself'),
  ('hier'),
  ('him'),
  ('himself'),
  ('hin'),
  ('hinter'),
  ('his'),
  ('how'),
  ('hube'),
  ('hubiera'),
  ('hubierais'),
  ('hubiéramos'),
  ('hubieran'),
  ('hubieras'),
  ('hubieron'),
  ('hubiese'),
  ('hubieseis'),
  ('hubiésemos'),
  ('hubiesen'),
  ('hubieses'),
  ('hubimos'),
  ('hubiste'),
  ('hubisteis'),
  ('hubo'),
  ('i'),
  ('ich'),
  ('if'),
  ('ihm'),
  ('ihn'),
  ('ihnen'),
  ('ihr'),
  ('ihre'),
  ('ihrem'),
  ('ihren'),
  ('ihrer'),
  ('ihres'),
  ('im'),
  ('in'),
  ('indem'),
  ('ins'),
  ('into'),
  ('is'),
  ('ist'),
  ('it'),
  ('its'),
  ('itself'),
  ('jede'),
  ('jedem'),
  ('jeden'),
  ('jeder'),
  ('jedes'),
  ('jene'),
  ('jenem'),
  ('jenen'),
  ('jener'),
  ('jenes'),
  ('jetzt'),
  ('just'),
  ('kann'),
  ('kein'),
  ('keine'),
  ('keinem'),
  ('keinen'),
  ('keiner'),
  ('keines'),
  ('können'),
  ('könnte'),
  ('la'),
  ('las'),
  ('le'),
  ('les'),
  ('lo'),
  ('los'),
  ('machen'),
  ('man'),
  ('manche'),
  ('manchem'),
  ('manchen'),
  ('mancher'),
  ('manches'),
  ('más'),
  ('me'),
  ('mein'),
  ('meine'),
  ('meinem'),
  ('meinen'),
  ('meiner'),
  ('meines'),
  ('mi'),
  ('mí'),
  ('mía'),
  ('mías'),
  ('mich'),
  ('mío'),
  ('míos'),
  ('mir'),
  ('mis'),
  ('mit'),
  ('more'),
  ('most'),
  ('mucho'),
  ('muchos'),
  ('muss'),
  ('musste'),
  ('muy'),
  ('my'),
  ('myself'),
  ('nach'),
  ('nada'),
  ('ni'),
  ('nicht'),
  ('nichts'),
  ('no'),
  ('noch'),
  ('nor'),
  ('nos'),
  ('nosotras'),
  ('nosotros'),
  ('not'),
  ('now'),
  ('nuestra'),
  ('nuestras'),
  ('nuestro'),
  ('nuestros'),
  ('nun'),
  ('nur'),
  ('o'),
  ('ob'),
  ('oder'),
  ('of'),
  ('off'),
  ('ohne'),
  ('on'),
  ('once'),
  ('only'),
  ('or'),
  ('os'),
  ('other'),
  ('otra'),
  ('otras'),
  ('otro'),
  ('otros'),
  ('our'),
  ('ours'),
  ('ourselves'),
  ('out'),
  ('over'),
  ('own'),
  ('para'),
  ('pero'),
  ('poco'),
  ('por'),
  ('porque'),
  ('que'),
  ('qué'),
  ('quien'),
  ('quienes'),
  ('s'),
  ('same'),
  ('se'),
  ('sea'),
  ('seáis'),
  ('seamos'),
  ('sean'),
  ('seas'),
  ('sehr'),
  ('sein'),
  ('seine'),
  ('seinem'),
  ('seinen'),
  ('seiner'),
  ('seines'),
  ('selbst'),
  ('sentid'),
  ('sentida'),
  ('sentidas'),
  ('sentido'),
  ('sentidos'),
  ('será'),
  ('serán'),
  ('serás'),
  ('seré'),
  ('seréis'),
  ('seremos'),
  ('sería'),
  ('seríais'),
  ('seríamos'),
  ('serían'),
  ('serías'),
  ('she'),
  ('should'),
  ('sí'),
  ('sich'),
  ('sie'),
  ('siente'),
  ('sin'),
  ('sind'),
  ('sintiendo'),
  ('so'),
  ('sobre'),
  ('sois'),
  ('solche'),
  ('solchem'),
  ('solchen'),
  ('solcher'),
  ('solches'),
  ('soll'),
  ('sollte'),
  ('some'),
  ('somos'),
  ('son'),
  ('sondern'),
  ('sonst'),
  ('soy'),
  ('su'),
  ('such'),
  ('sus'),
  ('suya'),
  ('suyas'),
  ('suyo'),
  ('suyos'),
  ('t'),
  ('también'),
  ('tanto'),
  ('te'),
  ('tendrá'),
  ('tendrán'),
  ('tendrás'),
  ('tendré'),
  ('tendréis'),
  ('tendremos'),
  ('tendría'),
  ('tendríais'),
  ('tendríamos'),
  ('tendrían'),
  ('tendrías'),
  ('tened'),
  ('tenéis'),
  ('tenemos'),
  ('tenga'),
  ('tengáis'),
  ('tengamos'),
  ('tengan'),
  ('tengas'),
  ('tengo'),
  ('tenía'),
  ('teníais'),
  ('teníamos'),
  ('tenían'),
  ('tenías'),
  ('tenida'),
  ('tenidas'),
  ('tenido'),
  ('tenidos'),
  ('teniendo'),
  ('than'),
  ('that'),
  ('the'),
  ('their'),
  ('theirs'),
  ('them'),
  ('themselves'),
  ('then'),
  ('there'),
  ('these'),
  ('they'),
  ('this'),
  ('those'),
  ('through'),
  ('ti'),
  ('tiene'),
  ('tienen'),
  ('tienes'),
  ('to'),
  ('todo'),
  ('todos'),
  ('too'),
  ('tu'),
  ('tú'),
  ('tus'),
  ('tuve'),
  ('tuviera'),
  ('tuvierais'),
  ('tuviéramos'),
  ('tuvieran'),
  ('tuvieras'),
  ('tuvieron'),
  ('tuviese'),
  ('tuvieseis'),
  ('tuviésemos'),
  ('tuviesen'),
  ('tuvieses'),
  ('tuvimos'),
  ('tuviste'),
  ('tuvisteis'),
  ('tuvo'),
  ('tuya'),
  ('tuyas'),
  ('tuyo'),
  ('tuyos'),
  ('über'),
  ('um'),
  ('un'),
  ('una'),
  ('und'),
  ('under'),
  ('uno'),
  ('unos'),
  ('uns'),
  ('unse'),
  ('unsem'),
  ('unsen'),
  ('unser'),
  ('unses'),
  ('unter'),
  ('until'),
  ('up'),
  ('very'),
  ('viel'),
  ('vom'),
  ('von'),
  ('vor'),
  ('vosostras'),
  ('vosostros'),
  ('vuestra'),
  ('vuestras'),
  ('vuestro'),
  ('vuestros'),
  ('während'),
  ('war'),
  ('waren'),
  ('warst'),
  ('was'),
  ('we'),
  ('weg'),
  ('weil'),
  ('weiter'),
  ('welche'),
  ('welchem'),
  ('welchen'),
  ('welcher'),
  ('welches'),
  ('wenn'),
  ('werde'),
  ('werden'),
  ('were'),
  ('what'),
  ('when'),
  ('where'),
  ('which'),
  ('while'),
  ('who'),
  ('whom'),
  ('why'),
  ('wie'),
  ('wieder'),
  ('will'),
  ('wir'),
  ('wird'),
  ('wirst'),
  ('with'),
  ('wo'),
  ('wollen'),
  ('wollte'),
  ('würde'),
  ('würden'),
  ('y'),
  ('ya'),
  ('yo'),
  ('you'),
  ('your'),
  ('yours'),
  ('yourself'),
  ('yourselves'),
  ('zu'),
  ('zum'),
  ('zur'),
  ('zwar'),
  ('zwischen')
on conflict do nothing;

-- knowledge.search_tsquery: websearch_to_tsquery('simple', ...) without the
-- stop words. NULL when nothing is left (a NULL tsquery matches nothing and
-- raises no notice).
create or replace function knowledge.search_tsquery(p_query text)
returns tsquery
language plpgsql stable
set search_path = ''
as $$
declare
  v_q tsquery := websearch_to_tsquery('simple', p_query);
  v_stop text[];
begin
  if numnode(v_q) = 0 then
    return null;
  end if;
  select coalesce(array_agg(s.word), '{}') into v_stop
  from knowledge.stopwords s
  where s.word = any (tsvector_to_array(to_tsvector('simple', p_query)));
  if cardinality(v_stop) > 0 then
    -- every term of the query that is a stop word is replaced by nothing
    v_q := ts_rewrite(
      v_q,
      format(
        $f$select quote_literal(w)::tsquery, ''::tsquery from unnest(%L::text[]) as w$f$,
        v_stop));
  end if;
  if numnode(v_q) = 0 then
    return null;
  end if;
  return v_q;
end
$$;

revoke all on function knowledge.search_tsquery(text) from public;

-- knowledge.search_chunks and knowledge.hidden_hits as in 0039 and 0040, with
-- the prepared query in v_q.
create or replace function knowledge.search_chunks(
  p_vec         public.vector,
  p_query       text,
  p_limit       int,
  p_pool        int,
  p_rrf_k       int,
  p_cutoff      float8,
  p_include     uuid[],
  p_exclude     uuid[],
  p_status      text,
  p_validity    text,
  p_attachments text
) returns table (
  document_id          text,
  chunk_index          int,
  content              text,
  score                float8,
  vector_distance      float8,
  title                text,
  valid                boolean,
  approved             boolean,
  rejected             boolean,
  rejected_reason      text,
  created_by_name      text,
  approved_by_name     text,
  storage_path         text,
  storage_content_type text,
  storage_preview_path text,
  content_type         text,
  graph_status         text,
  graph_status_detail  text,
  fts_total_matches    bigint,
  valid_until          timestamptz,
  expired              boolean,
  chunk_count          int
)
language plpgsql stable security definer
set search_path = ''
set plan_cache_mode = 'force_custom_plan'
set jit = off
as $$
#variable_conflict use_column
declare
  v_all boolean := coalesce(knowledge.can_see_all(), false);
  v_ids uuid[];
  v_q tsquery := knowledge.search_tsquery(p_query);
begin
  if not v_all then
    v_ids := array(select knowledge.visible_document_ids());
  end if;

  return query
  with vec as (
    select nearest.id, nearest.dist,
           row_number() over (order by nearest.dist) as rnk
    from (
      select c.id, c.embedding operator(public.<=>) p_vec as dist
      from public.document_chunks c
      join public.documents d on d.id = c.document_id
      where c.embedding is not null
        and (v_all or c.document_id = any (v_ids))
        and d.valid
        and (d.valid_from is null or d.valid_from <= now())
        and (d.valid_until is null or d.valid_until >= now() or v_all)
        and (p_include is null or exists (
          select 1 from public.document_departments dd
          where dd.document_id = d.id and dd.department_id = any (p_include)))
        and not exists (
          select 1 from public.document_departments dd
          where dd.document_id = d.id and dd.department_id = any (p_exclude))
        -- docfilter.SQL, copied (see the header of this function)
        and (p_status = ''
             or (p_status = 'approved' and d.approved_at is not null)
             or (p_status = 'pending' and d.approved_at is null and d.rejected_at is null)
             or (p_status = 'rejected' and d.rejected_at is not null))
        and (p_validity = ''
             or (p_validity = 'current' and d.valid
                 and (d.valid_from is null or d.valid_from <= now())
                 and (d.valid_until is null or d.valid_until >= now()))
             or (p_validity = 'expiring' and d.valid
                 and d.valid_until is not null
                 and d.valid_until >= now()
                 and d.valid_until <= now() + make_interval(days => 30))
             or (p_validity = 'expired' and d.valid_until is not null and d.valid_until < now())
             or (p_validity = 'invalid' and not d.valid)
             or (p_validity = 'lapsed' and (not d.valid or (d.valid_until is not null and d.valid_until < now()))))
        and (p_attachments = ''
             or (p_attachments = 'with' and exists (
                 select 1 from public.document_attachments da where da.document_id = d.id))
             or (p_attachments = 'without' and not exists (
                 select 1 from public.document_attachments da where da.document_id = d.id)))
      order by c.embedding operator(public.<=>) p_vec
      limit p_pool
    ) nearest
    where nearest.dist <= p_cutoff
  ),
  fts_matches as (
    select c.id,
           ts_rank(c.fts, v_q) as rank,
           count(*) over () as total_matches
    from public.document_chunks c
    join public.documents d on d.id = c.document_id
    where c.fts @@ v_q
      and (v_all or c.document_id = any (v_ids))
      and d.valid
      and (d.valid_from is null or d.valid_from <= now())
      and (d.valid_until is null or d.valid_until >= now() or v_all)
      and (p_include is null or exists (
        select 1 from public.document_departments dd
        where dd.document_id = d.id and dd.department_id = any (p_include)))
      and not exists (
        select 1 from public.document_departments dd
        where dd.document_id = d.id and dd.department_id = any (p_exclude))
      -- docfilter.SQL, copied (see the header of this function)
      and (p_status = ''
           or (p_status = 'approved' and d.approved_at is not null)
           or (p_status = 'pending' and d.approved_at is null and d.rejected_at is null)
           or (p_status = 'rejected' and d.rejected_at is not null))
      and (p_validity = ''
           or (p_validity = 'current' and d.valid
               and (d.valid_from is null or d.valid_from <= now())
               and (d.valid_until is null or d.valid_until >= now()))
           or (p_validity = 'expiring' and d.valid
               and d.valid_until is not null
               and d.valid_until >= now()
               and d.valid_until <= now() + make_interval(days => 30))
           or (p_validity = 'expired' and d.valid_until is not null and d.valid_until < now())
           or (p_validity = 'invalid' and not d.valid)
           or (p_validity = 'lapsed' and (not d.valid or (d.valid_until is not null and d.valid_until < now()))))
      and (p_attachments = ''
           or (p_attachments = 'with' and exists (
               select 1 from public.document_attachments da where da.document_id = d.id))
           or (p_attachments = 'without' and not exists (
               select 1 from public.document_attachments da where da.document_id = d.id)))
  ),
  fts as (
    select m.id, row_number() over (order by m.rank desc) as rnk, m.total_matches
    from fts_matches m
    order by m.rank desc
    limit p_pool
  ),
  fused as (
    select coalesce(v.id, f.id) as id,
           v.dist as vector_distance,
           (coalesce(1.0 / (p_rrf_k + v.rnk), 0) + coalesce(1.0 / (p_rrf_k + f.rnk), 0))::float8 as score,
           f.total_matches as fts_total_matches
    from vec v
    full outer join fts f on v.id = f.id
  )
  -- No visibility filter here: fused only holds ids that passed one of the
  -- arms. The join is by primary key.
  select c.document_id::text, c.chunk_index, c.content, fused.score, fused.vector_distance,
         d.title, d.valid, (d.approved_at is not null), (d.rejected_at is not null), d.rejected_reason,
         d.created_by_name, d.approved_by_name, d.storage_path, d.storage_content_type,
         d.storage_preview_path, d.content_type, d.graph_status, d.graph_status_detail,
         fused.fts_total_matches, d.valid_until,
         (d.valid_until is not null and d.valid_until < now()),
         (select count(*) from public.document_chunks x where x.document_id = c.document_id)::int
  from fused
  join public.document_chunks c on c.id = fused.id
  join public.documents d on d.id = c.document_id
  order by fused.score desc, c.document_id, c.chunk_index
  limit p_limit;
end
$$;

revoke all on function knowledge.search_chunks(public.vector, text, int, int, int, float8, uuid[], uuid[], text, text, text) from public;
grant execute on function knowledge.search_chunks(public.vector, text, int, int, int, float8, uuid[], uuid[], text, text, text) to authenticated;

create or replace function knowledge.hidden_hits(
  p_vec          public.vector,
  p_query        text,
  p_pool         int,
  p_max_distance float8
) returns int
language plpgsql stable security definer
set search_path = ''
set plan_cache_mode = 'force_custom_plan'
set jit = off
as $$
declare
  v_ids uuid[];
  v_q tsquery := knowledge.search_tsquery(p_query);
  v_hidden int;
begin
  if auth.uid() is null or coalesce(knowledge.can_see_all(), false) then
    return 0;
  end if;
  v_ids := array(select knowledge.visible_document_ids());

  with vec as (
    select nearest.document_id
    from (
      select c.document_id, c.embedding operator(public.<=>) p_vec as dist
      from public.document_chunks c
      join public.documents d on d.id = c.document_id
      where c.embedding is not null
        and d.valid
        and (d.valid_from is null or d.valid_from <= now())
        and (d.valid_until is null or d.valid_until >= now())
      order by c.embedding operator(public.<=>) p_vec
      limit p_pool
    ) nearest
    where nearest.dist <= p_max_distance
  ),
  fts as (
    select c.document_id
    from public.document_chunks c
    join public.documents d on d.id = c.document_id
    where c.fts @@ v_q
      and d.valid
      and (d.valid_from is null or d.valid_from <= now())
      and (d.valid_until is null or d.valid_until >= now())
    order by ts_rank(c.fts, v_q) desc
    limit p_pool
  )
  select count(distinct cand.document_id)::int into v_hidden
  from (select vec.document_id from vec union all select fts.document_id from fts) cand
  where not (cand.document_id = any (v_ids));

  return v_hidden;
end
$$;

revoke all on function knowledge.hidden_hits(public.vector, text, int, float8) from public;
grant execute on function knowledge.hidden_hits(public.vector, text, int, float8) to ks_app;

commit;
