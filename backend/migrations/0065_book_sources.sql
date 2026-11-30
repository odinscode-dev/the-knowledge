-- 0065_book_sources.sql — where learning material comes from.
--
-- A document taken from a book names the book: its title and edition, both or
-- neither. The page of each passage is not stored here but in the text itself, as a
-- marker `<!-- page 18 -->` (also "Seite"/"página") before the page's text; the server
-- derives every chunk's pages from those markers (internal/source), so chunking,
-- patches and versions need no extra bookkeeping. Material that is not a book carries
-- its source in the document title.

begin;

alter table public.documents
  add column book_title   text check (char_length(book_title) between 1 and 300),
  add column book_edition text check (char_length(book_edition) between 1 and 100),
  add constraint documents_book_complete check ((book_title is null) = (book_edition is null));

create index documents_book_idx on public.documents (lower(book_title), lower(book_edition))
  where book_title is not null;

commit;
