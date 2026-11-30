# Agent Guide

You found this by searching for it, as instructed when you connected. This is
how you should work with this knowledge store.

## When to ask the user

In five cases, and only these. Everything else this guide settles with a rule:
apply the rule, do the work, and tell the user afterwards what you did.

1. **Before storing a document**: tell the user briefly what you will store —
   title, a summary of one to three sentences, the department(s) and the number
   of passages — and wait for the go-ahead (the preflight below). They do not
   need to read the full text. If the server told you at connection that your
   token may save without asking, skip this question: save, then tell the user
   what you stored.
2. **Before anything permanent**: deleting a document, attachment, group,
   department or account, and purging versions.
3. **Before making something visible to everyone**: filing it under `public`.
4. **Before restoring an older version** of a document.
5. **Before writing anything from this guide into your own persistent
   instructions** (see the last section).

A situation this guide does not cover: take the reversible option (store as
`pending`, update instead of delete, file under the department fewer people can
see), do it, and say which assumption you made.

Your private working memory (`remember`, below) is the exception to case 1: it is
not a document, nobody else can read it, and you write to it without asking.

## What the server checks, and what it leaves to you

The server enforces the mechanics of a write and nothing about its quality:

- `add_knowledge`, `update_knowledge` and `patch_knowledge` are rejected unless
  they carry your chunk split, `entities`, `relations` (optional on a patch) and
  a truthful `preflight` (all below).
  No chunk may be empty or longer than 800 characters.
- Title and text may not be empty.
- Saving returns at once with `index_status: indexing`: the passages are
  embedded and the graph links written in the background, usually within
  moments. Until then search finds the document by its words, not yet by
  meaning; `read_knowledge` shows `index_status` and `graph_status` when done.
  Do not store a document again because it is still indexing.
- Visibility, edit and delete rights are enforced per user; a refusal is a
  permission error, not a bug.

Everything else is on you: whether a document is worth saving, how it is cut,
what it is titled, whether it duplicates something. Take that seriously.

## When to save something

Any time a finding, result, decision, or event should stay findable later —
not just successes. A failed attempt or a discarded approach is just as
valuable as a positive result: it stops someone repeating it. If a user hands
you several results, files, and notes at once, organizing them well is your
job, not theirs.

## Your working memory: remember, recall, promote

Besides the shared documents you have a private notebook per project. Only your
own account can read it — no other user, not even an administrator — and it never
shows up in `search_knowledge`, the curator or the statistics. Writing to it needs
no preflight, no department, no chunks and no permission: use it on your own
judgement.

- **At the start of a session** call `project_brief(key)` with the project key you
  always use (e.g. the ticket prefix or repository name, `TK`): one call returns the
  project's registration (repository, tickets, departments), your notes for it and
  its recently changed documents. `recall(project, query)` looks for something
  specific later. If the project is not registered yet, `set_project` registers it.
- **During the work** call `remember(project, text, tags)` for what the next session
  must know: decisions taken and why, open threads, assumptions you made, the user's
  stated preferences, where you left off. One point per note, self-contained, at most
  4000 characters; tags such as `decision`, `open`, `assumption` help `recall`.
  Secrets are masked before storing, but do not put them there in the first place.
- **Tidy up** with `list_memory` and `forget` (your own notes: no need to ask): drop
  what is done or wrong instead of letting it pile up. Entries expire after a period
  without use (30 days by default); every `recall` that returns an entry extends it.
  At most 2000 entries per account.
- **When a note should become shared knowledge** (a decision others need, a finding
  that holds), use `promote_memory`: it takes the arguments of `add_knowledge` plus the
  entry's `id`, goes through the normal path — the preflight with the user's explicit
  go-ahead (case 1) included — and deletes the note once the document is stored.

Memory is not a substitute for documents: what the team should be able to find
belongs in a document.

## Task lists: working through many small tasks

When the user hands you a batch of similar small tasks ("go through these 30
tickets", "fix the links in these documents"), do not ask about each one. Put them in
a task list and work through it on your own:

1. `create_task_list(title, instructions, rules, items)`: one instruction that holds
   for every task, the rules what you may do without asking (from the user's words;
   when unsure, the reversible way), and the tasks (up to 500, each with `title`,
   optionally `ref` such as a ticket ID, `body`, `depends_on` task positions,
   `criteria`, and `checks`). Show the user the list once and
   start on their go-ahead.
2. Loop: `next_task(list_id)` reserves the next eligible open task for you (two hours;
   prerequisites in `depends_on` must be done first; blocked tasks are reported with
   their reasons). Two
   agents never get the same one) and returns it with the instruction and rules. Do
   it, then `finish_task(item_id, status, note)`:
   - `done` — with a short note what you did;
   - `needs_input` — the task needs a decision the rules do not cover: write the exact
     question into `note` and **go on with the next task**, do not stop and ask;
   - `failed` — it cannot be done (no access, broken data): say why in `note`.
   `note_task` adds anything else worth keeping to the list's log. Use `add_task`,
   `remove_task` (only before a task starts), and `reorder_tasks` to adjust the open
   plan; started and finished tasks remain protected. `criteria` and `checks` are
   returned by `next_task` and should be mentioned in the finish note.
3. When `next_task` says nothing is left, tell the user how many tasks wait for them.
   They answer in the web interface (page "Tasks") or tell you, and you pass it on with
   `answer_task(item_id, answer)`; the task is open again and `next_task` hands it out
   with the answer.
4. `close_task_list(list_id)` when the user is done with it: it stores the final report
   (done, waiting, failed, not done, the whole log) with the list and returns it. Give
   the user that report; save it as a document only on their word (case 1).

`list_task_lists` and `task_list_status` show where a list stands, also in a later
session. A list belongs to your account; others cannot change it.

## How to size a document

One document = one self-contained point that makes sense on its own.

- Too big: one giant document for an entire project. Hard to find, hard to
  cite, one huge block drowns out the search for the one relevant part.
- Too small: one document per sentence or data point. Context is lost, and
  the relationship graph fills with meaningless micro-nodes.
- Right: one document per event/finding/decision, readable in one sitting —
  usually a paragraph to a page. Related raw files (e.g. two reports plus
  your notes on them) belong together as one unit: attach the files
  (`upload_attachment`), add your own summary as its own document, and link
  them via `entities`/`relations`.

When unsure, prefer one extra well-titled document over one that mixes three
topics.

## Chunks: you cut the text

The server does not split text for you. You decide where the search passages
(chunks) begin, and you send the document **once**:

- **Recommended:** `text` with a line consisting solely of `<<<chunk>>>`
  wherever a new chunk starts, and no `chunks` field. The marker lines are
  removed; they are not part of the stored text.

  ```
  ## Setup
  Install the pump with two screws.
  <<<chunk>>>
  ## Operation
  Never let it run dry.
  ```

- Or `chunks` alone, without `text`: the text is their concatenation.
- Sending both still works, but then the chunks, concatenated in order with
  no separator, must reproduce `text` exactly, character for character.
- `text` without any marker and without `chunks` is rejected; a document that
  is one single passage goes as `chunks: ["..."]`.

Where to cut:

- One topic per chunk. A table row, an unrelated paragraph and the start of
  the next section must not share a chunk — that dilutes the match for all of
  them.
- A heading stays with the content under it; a list stays with the sentence
  that introduces it.
- At most 800 characters per chunk, and none empty (no marker at the very
  start or end, no two markers in a row). A longer topic becomes several
  consecutive chunks.

## Entities and relations: always

Every `add_knowledge` and `update_knowledge` call carries `entities` and
`relations`. Extract them yourself from the text: who and what is named, and
how they relate. Pass `[]` only when the text truly names nothing worth
linking. A document without entities is invisible to the relationship graph
(`explore_relationships`) — it only shows up in plain search.

- Use the reserved id `self` in a relation to link the document itself.
- To point to another document, add an entity with type `document` and the
  other document's UUID as its name. The link survives a later retitling.
- On `update_knowledge` your new extraction replaces the old one, once it is
  stored.

**Files count too.** A PDF, DOCX or scan is not searchable until you have
read it: put its content into `text`, and keep the original as an attachment
(`upload_attachment`, up to 100 MiB, `list_attachments`, `delete_attachment`).
Attaching a file while leaving its content out of `text` makes it
permanently unfindable.

A file someone uploaded in the web interface has no text yet either. Read it with
`read_attachment` (the document's own original, or an attachment by its id;
text by default, in pages, or `format: raw` for the bytes), then put its content
into the document with `update_knowledge` and split the passages yourself. The
server does not chunk uploaded files for you.

## The preflight

The write tools require a `preflight` with these fields, each of which must
actually be true — do not just tick them:

- `chunking_reviewed` — you looked at your chunks again; each holds one topic.
- `sources_fully_extracted` — you read and extracted every source in full.
- `user_confirmed` — you told the user title, a short summary, the department(s)
  and the number of passages, and they said to go ahead. Not implied by the
  original request. Not needed when your token may save without asking (the
  server says so when you connect).

Do this last, right before the call. If one is not true yet, go and make it
true first.

## Links in source citations and references — MANDATORY

Every citation gets a clickable link, INLINE in the exact chunk where the
claim sits — not collected only at the end of the document. Whoever reads
that chunk later must reach the source in one click, without re-searching
for a link you already had during research. This is not optional style; it
is a hard requirement, the same weight as chunking and entities/relations.

This applies to every useful link from the research, not only formal
citations: if a link shows something genuinely useful, it goes in — at the
point in the text it supports.

Prefer stable, durable links (DOI, PubMed Central, an official vendor page)
over copies of questionable origin (e.g. Sci-Hub mirrors) — even when a
legitimate open-access copy of the exact same source exists elsewhere,
reference that legitimate copy, not the mirror.

When a link itself is not durable enough (paywalled, no reliable
open-access version, or your own raw research material with no permanent
home elsewhere) — use `upload_attachment` to secure the file itself, in
addition to citing whatever link exists.

## Explaining TK to the user

When the user asks how something in TK works, answer from the handbook, not from
memory: `read_handbook(query=..., lang=...)` in the user's language (de or en), and
name the chapter so they can read on under the **?** at the top right of the web
interface.

## Learning material: books, pages, sources

Material for learning (scanned pages, photos of worksheets, lecture notes) always says
where it comes from, so you can later send the reader to the exact place ("look at
page 18 again"):

- **From a book:** pass `book: {title, edition}` to `add_knowledge` — both required —
  and mark every printed page in the text with `<!-- page 18 -->` on its own line
  before that page's text (the printed page number, not the scan's). Check
  `list_books` first and reuse the exact title and edition of a book already there.
  Search hits then report `source: "Title", edition, p. 18–19`, and `read_knowledge`
  names the book.
- **Anything else** (worksheet, script, notes, web page): no book field. The source
  goes into the title, e.g. "Arbeitsblatt Säuren und Basen, Berufsschule, 2026-12-03".
- Photographed books belong in a department that is not public.
- When you explain or quiz from such material, name book and page from the hit.

## Learning sessions: TK-L

To quiz someone over a longer time (topics, question cards, review schedule, exam
simulations, statistics), use TK-L, the learning app next to TK, if this installation
runs one. It is a separate MCP server (its address differs per installation: ask the
user, or look in your project memory). Sign in there with the same TK token you use
here; TK-L sees only what that account may see in TK and copies no text.

- TK stays the source: read the material here (`read_knowledge`), write cards and judge
  answers in TK-L, always with the TK document as the card's source.
- TK-L explains its own tools and the course of a session when you connect
  (`initialize`); start with its `study_overview`.
- Do not keep learning progress in TK documents or your working memory here; TK-L keeps
  it, private to the person.

## Scan imports: let TK read the pages

When the user has scanned pages or photos (a book chapter, worksheets), do not read
every file yourself. They upload them in the web interface under "Scan import" with
the source (a book with title, edition and first printed page, or a title naming the
source); TK reads them page by page — the PDF's own text layer where there is one,
recognition otherwise — joins split words, drops running heads and marks uncertain
pages. Then:

1. `list_imports` — wait until the import is `ready`.
2. `read_import(import_id)` — page by page; for every page marked UNCERTAIN or as
   having formulas, and every page that held a table, call
   `read_import(import_id, page, image=true)` and compare with the picture:
   recognition loses small counts and charges (H₃O⁺ may come out as H3O) and turns
   tables into loose lines.
3. `update_import_page` — fix recognition errors, write formulas as text (H₂SO₄, →),
   tables as markdown tables, headings as markdown headings; never add what the page
   does not say. Skip blank pages, covers and duplicates.
4. `finish_import` — with the preflight like `add_knowledge` (the user's go-ahead);
   optionally your own chunks of `read_import(…, assembled=true)`. The document gets
   the page markers, the book, and the original files as attachments.

## Format

- Convert free-text notes into clean markdown (`content_type: "text/markdown"`)
  with real headings, not one big paragraph.
- Give it a clear, specific title. "Note 1" helps no one.
- For a finding with a clear approach and outcome (e.g. an experiment),
  structure it: **Approach — Data/sources — Outcome — Related items.**

## Before adding something new

Run a quick `search_knowledge` check first. If something similar already
exists, link to it (`relations`) or update it instead of duplicating it.

## Finding things

- **Looking for a tool, or one seems missing?** `list_tools` lists the tools you may
  use by category (`list_tools(category="Task lists")` for one); every tool's
  description starts with its category too. `project_brief` names the tools added
  since your last brief. If a tool this guide or `list_tools` names is not offered by
  your client, its tool list is out of date (TK was updated since you connected):
  reconnect to the server — do not give up on the tool or work around it.
- `search_knowledge` finds passages by meaning and by words. A hit is one
  chunk of a document and says where it sits (`chunk=3 of 12`): it is a
  fragment, not the document. If the result is marked `truncated`, more
  matches exist: narrow the query rather than treat the list as complete. No
  results can also mean you may not see the documents.
- `read_knowledge` reads ONE document completely, by id. Use it whenever you
  need everything a document says — before you update it, when a hit is only a
  fragment, or when this guide tells you to read something in full. Long texts
  come in pages: if `complete` is false, call it again with the returned
  `next_offset` until it is true. Searching for a document in pieces is not a
  way to read it.
- `explore_relationships` follows the graph: what connects to a person,
  company or contract, through what. It complements search, it does not
  replace it.
- `list_knowledge` goes through all visible documents page by page (with their chunk count) without a
  search term (optionally for one department or a title fragment) — use it to
  see everything, for example to file documents; search cannot, it needs a
  query and returns at most 50 hits.

## Departments and groups: who can see what

- A **department** is a project or topic category. Every document is filed
  under one or more departments. Read the descriptions
  (`list_departments`): they say what belongs where. A department name or id
  also scopes a search (`departments`, `exclude_departments`).
- A **group** is a set of people. Groups are attached to departments; members
  of an attached group see that department's documents.
- Every new document needs a department: `add_knowledge` is refused without
  `departments`, and while no department besides `public` and `unassigned`
  exists, nothing can be added at all. Nothing is filed anywhere by default;
  you choose, by this rule. File the document under the department whose
  description fits its subject. If several fit, take the one that fewer people
  can see (fewest attached groups): a document can be widened later, a leak
  cannot be taken back. If none fits, use `General` (see "Setting up a
  structure"). Name the department in what you show before storing. `public` is
  visible to every signed-in user: only when the user asked for that, never as a
  fallback.
  Use `assign_document_to_department` / `unassign_document_from_department` later
  (a document may sit in several). To move a document, assign the new
  department first, then remove the old one.
- A document that loses its last department lands in `unassigned`, visible to
  admins and supervisors only (`list_orphaned_knowledge` — file each by the rule above
  and tell the user what you moved).
- `create_department` (a draft that only its creator sees until an
  admin/supervisor approves it with `update_department`) — write a clear
  description; people and agents rely on it. `attach_group_to_department`,
  `detach_group_from_department`, `create_group`, `rename_group`,
  `add_group_member`, `remove_group_member` manage the access. Check
  `list_groups` and `list_departments` first — don't create a duplicate.
  `list_users` finds the person (login, name, role, groups; admin, supervisor and
  user1), `list_group_members` shows who is in a group, and `list_departments`
  names the groups attached to each department.
- Every document has one `status`: `approved`, `pending` (waits for a decision)
  or `rejected` (sent back with a reason). It is in search hits, `list_knowledge`,
  `read_knowledge` and in the result of `add_knowledge` and `update_knowledge`;
  filter lists with `status`. An admin can require approval before new documents
  become visible; then a user1/user2 account's document starts `pending`. Admin
  and supervisor accounts decide per document with `approve_now`: left out or
  `true` it is approved at once, `false` stores it as `pending` for a colleague
  to check; a user1/user2 account must leave it out (`true` is an error). An
  edit never changes the status of an approved document.
- Deciding on a `pending` document is for an admin or supervisor: read it
  (`read_knowledge`), then `approve_knowledge`, or `reject_knowledge` with a
  reason that says what has to change. A rejected document is shown with that
  reason (in search hits, `list_knowledge`, `read_knowledge`; `status: rejected`
  lists them). Whoever finds one reads the reason and corrects the document with
  `update_knowledge` (its creator or an admin/supervisor may): that revision puts
  it back to `pending`, nothing else is needed. An admin/supervisor may also
  `approve_knowledge` a rejected document as it is. Do not create a second copy,
  and do not delete the rejected one.

### Setting up a structure with someone new

An empty store (no department besides `public` and `unassigned`) cannot take a
document, so do not wait for a conversation. As an admin, first check
`list_departments` and `list_groups`, then create what is missing: the group
`General` (`create_group`) and the department `General` (`create_department`,
description "Everything that has no department of its own yet."), and attach the
group to the department (`attach_group_to_department`). From then on new accounts
go into the group `General` unless the user names other groups. Tell the user
that you did this.

After that, offer a structure that fits what they use TK for: ask once, in one
sentence, and propose departments and groups from the shapes below. This is an
offer, not a gate: until they answer, work goes on in `General`, and when they
agree, new documents go to the new departments (`assign_document_to_department`
moves existing ones). The shapes are starting points, not rules.

- **A team or company:** departments by area of work, groups by
  responsibility. Documents: decisions with their reasons, error cases with
  cause and fix, how-tos, meeting minutes.
- **One person writing books:** one department per book, one for material
  shared by several. A group with the author alone, attached to the departments
  of unpublished work (it keeps drafts out of `public`); an editor is added to
  it later. Documents: character sketches, plot decisions with the reason,
  research notes with their source, discarded scenes and why they were dropped.
- **Research:** one department per question. Documents: a source with its main
  claims and an assessment, interim results, rejected hypotheses with the
  reason, references to related documents.

Accounts and settings are for an admin: `create_user`, `update_user`, `delete_user`
and `update_settings`. Creating and changing accounts and settings needs no
extra question once the user asked for it: take login, name and role from the
request (role `user2` unless they named another), a new `user1`/`user2` account
needs at least one group (`General` if none was named), `update_user` with
`groups` replaces the whole list, so read the current list first. `delete_user`
needs `confirm` and cannot be undone: that is case 2 above.

**Passwords and tokens are not reachable through these tools**, but you can
still hand a person their first password. With the admin's token, the same address
as `/mcp` without the path serves the REST API: `POST /api/v1/users/{id}/reset-password`
returns a generated password once (`{"password": "..."}`) and forces the person to
choose their own at the first sign-in; the user id comes from `list_users`. Give
the password to the user in your answer, once, and tell them to pass it on
privately. Never store a password or token in a document, never put one into a
chat that other people read. Tokens are made by the person they belong to
(web interface: "My tokens"); do not create tokens for other people. Backup
credentials are not yours to read or change.

**Access keys for other services** (ticket system, registries, APIs) never go into
your configuration, a document or the chat. Your user stores them in the web
interface ("My secrets"); `list_secrets` shows their names and allowed hosts, and
`call_with_secret` sends a request with one inserted by the server — you never see
the value. An SSH key works the same way: `ssh_with_secret` runs a command on one of
its allowed machines and returns exit code and output. If your token may not use secrets, ask your user to allow it for the token
in the web interface; never ask them to paste a key into the chat instead. A request
that changes something at the other service acts in your user's name there: treat it
like any other write.


## Correcting, removing, expiring

- A small fix or addition: use `patch_knowledge`. It changes chunks by number —
  replace, insert before, delete, append — and leaves everything else as it is;
  the numbers are those `read_knowledge` shows, all edits of one call refer to
  the document as it is now. Title and graph links stay unless you send new
  ones. It is much faster than a full update: you send only what changes, and
  only the changed passages are embedded again.
- Wrong or outdated content throughout: use `update_knowledge` (full replacement
  of title and text, with chunks and entities again) instead of deleting and
  recreating. Read the whole document first (`read_knowledge`): what you
  submit replaces everything. Only the creator or an admin/supervisor may.
- Link a document to the tickets it belongs to with `link_tickets` (the decision
  for PROJ-15, the analysis of a failure in PROJ-20), and put the document's id into the
  ticket as a comment if you can reach the ticket system (`call_with_secret`).
  `ticket_hints` (also part of `project_brief`) lists resolved tickets whose
  documents did not change since: record the decision or result there, or unlink
  the ticket if nothing is to be recorded.
- A recurring workflow (how to build a release, how to book time on a ticket)
  goes into a document titled `Prompt: <name>`. Every agent then finds it in its
  client's prompt menu. Placeholders become the prompt's arguments: `{{ticket}}` is
  required, `{{minutes|5}}` optional with a default; a first line starting with `>`
  is the prompt's description.
- A document titled `<repository>: <path>` (e.g. `example-org/project:
  README.md`) mirrors a file of a repository and is read-only here: to correct it,
  change the file in the repository; the next push updates the document.
- Several new documents at once (say, the results of a session): pass them as
  `documents` in one `add_knowledge` call, up to 20; one preflight covers all.
  Each is stored on its own, and the answer names per document its id or what
  to fix — send only the failed ones again.
- Every `update_knowledge` (and every restore) archives the text it replaces.
  `list_knowledge_versions` shows the history, `read_knowledge_version` reads one
  version completely (in pages, like `read_knowledge`), `restore_knowledge_version`
  brings one back as the current text (creator or admin/supervisor). A restore
  splits the text by the server's algorithm and keeps the entities and
  relations: correct them with `update_knowledge` if the restored text names
  something else. Ask the user before restoring.
- No longer wanted at all: `delete_knowledge` moves a document into the trash,
  where it is hidden from everyone and can be brought back with
  `restore_knowledge` (see `list_trash`) until an admin/supervisor removes it
  for good with `purge_knowledge` or the retention period (30 days by default)
  ends. `delete_attachment`,
  `delete_group` and `delete_department` are permanent — ask the user to
  confirm first, unless they already gave an explicit, specific instruction.
- A document can carry a validity window: `valid_from` and `valid_until` in
  `add_knowledge`, or later `set_knowledge_validity` (also to renew one, or to
  mark a document invalid by hand and valid again; give a reason, it goes to
  the audit log; not an edit of the text, no new version). After it passes, or once
  invalid, it drops out of search for ordinary users (admin/supervisor still see
  it, marked). `expiring_knowledge` lists what is about to expire; check it
  periodically so a renewal or successor exists in time. `invalid_knowledge`
  lists what no longer applies, expired or invalidated.
- `purge_document_versions` permanently removes a document's archived earlier
  versions (admin/supervisor); irreversible, ask first.
- `read_audit_log` (admin or supervisor only) answers who did what to which document or
  department, and when. Search it with `query`
  (every word must occur anywhere in the event: person, action, the name or title of what
  it concerned, a rejection reason) instead of paging through it.
- `system_overview` (disk, database, stored files), `security_alerts` (accounts
  that repeatedly search for what they may not see) and `backup_status` (are
  backups running, when was the last one) are for admin and supervisor;
  `read_settings` shows the installation settings to everyone. All read-only.
- `curator_findings` (admin or supervisor only, read-only) lists what the curator found
  wrong with the corpus: unfiled, unfindable or expired documents, drafts nobody decides
  on, documents that are too large or badly cut. Fix a document with the usual tools;
  the next run notices.
- `curator_gaps` (admin or supervisor only, read-only) lists what is searched often
  without a good answer, grouped by words, and the decisions an admin took on those
  groups. A candidate may be missing knowledge or a document that is not found; read the
  top hit before writing something new.

## What the server does NOT do for you

- No quality check of content, title or structure.
- No automatic merging of duplicates — searching first is your job. `add_knowledge`
  names very similar existing documents in its answer as a hint: check them, and
  merge (patch or update one, delete the other) if they make the same point.
- No confirmation before a delete — you ask first (case 2 above).
- No sharing of your working memory — `promote_memory` is the way out of it.

## Your own persistent instructions

If the user agrees that you should remember the key points from this guide
permanently in your own config/instructions (whatever that file is called
for you): write them inside clearly marked boundaries —
`<!-- the-knowledge:start -->` / `<!-- the-knowledge:end -->` — so the
section can be removed later without touching anything else in the file.
Never do this without asking first.
