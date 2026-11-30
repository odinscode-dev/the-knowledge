# The Knowledge feature reference

Use this reference to look up behavior, permissions, and implementation details.
Start with [your first session](docs/FIRST-SESSION.md) for a short example you can
try on a running instance.

TK is a self-hosted knowledge server for company knowledge (SOPs, decisions, contracts, minutes, incident reports). AI agents read and write over **MCP** (Streamable HTTP) or REST; people maintain the collection in the **web front end**. Permissions, source citations and data sovereignty are at the core of the product.

---

## 1. Features

### Storing knowledge

- **Documents** with title, text (Markdown or plain text), passages (chunks), entities and relations.
- **Attachments** per document (original files up to 100 MiB), downloadable and deletable; a file's original document is kept.
- **File upload in the browser** (PDF, DOCX, XLSX, PPTX, images, text, up to 32 MiB): the file is stored byte for byte and displayed, but **not searched automatically**. An agent reads it with `read_attachment` and stores the content as text via `update_knowledge`.
- **Preview** for Office files: DOCX/XLSX/PPTX are converted to PDF for viewing (`office2pdf`, Apache-2.0).
- **Text extraction** (for `read_attachment` and for repairing old documents): UTF-8 text, PDF, DOCX/XLSX/PPTX, images via OCR (Tesseract), fully scanned PDFs via rasterization (Poppler) plus OCR.
- **Versions**: every change and every restore archives the replaced text. Versions can be listed, read, restored and permanently removed (admin/supervisor).
- **Validity**: `valid_from`, `valid_until`, can be marked invalid by hand (with the reason in the audit log). Expired and invalid documents disappear from search for ordinary users; admin/supervisor still see them, marked. Lists for "expiring soon" and "no longer valid".
- **Approval workflow** (optional, admin setting): new documents from user1/user2 start as `pending`; admin/supervisor approve them or reject them with a reason. A rejected document is corrected via `update_knowledge`, which puts it back to `pending`. Admin/supervisor can decide for themselves when creating (`approve_now`).

### Working memory for agents

- **Private notes per project** (`remember`, `recall`, `list_memory`, `forget`, `promote_memory`): an agent records what the next session needs to know (decisions, open threads, assumptions, where it left off) without asking the user. Not a document: no preflight, no approval, no department, no chunks or entities, no embedding on write, no audit log entry.
- **Visible only to the account itself**, not even to admins and supervisors (RLS in the database, separate table `memory.entry`). Never shows up in search, in the curator, in search statistics, gap analysis or the graph. The `ks_app` role has no access to the table; only the cleanup run, through a dedicated function.
- **Entry**: project key as free text (e.g. `TK`, case-insensitive), text up to 4000 characters, up to 10 tags. Secrets (tokens, keys, passwords) are masked before saving, like the search texts of the gap analysis. At most 2000 entries per account (expired ones do not count), after that a clear error message. Text, project and tags are fixed once written (forget and write again).
- **Finding it again**: `recall(project)` without a search term returns the newest first; with a search term, full-text search (every word, also as a word prefix, without stop words) ranked by relevance and age. `list_memory` shows IDs, age, expiry and the beginning of the text, for one project or all.
- **Expiry**: an entry expires after `KS_MEMORY_TTL_DAYS` (default 30) days without use; every `recall` that returns it extends it to the full period again (`list_memory` does not). Expired entries are invisible immediately; an hourly run, like the one for the trash, removes them.
- **Turning it into knowledge**: `promote_memory` takes the arguments of `add_knowledge` plus the entry's ID, goes through the normal write path (preflight with the user's consent, department, audit log) and deletes the entry only once the document has been saved.
- Read-only tokens may use `recall` and `list_memory`; `remember`, `forget` and `promote_memory` need `write` and count towards the write rate limit.

### Task lists (bulk tasks)

- **Purpose**: an agent works through many small, similar tasks (e.g. 30 tickets) on its own, without asking for each one. A list has a title, an instruction for all tasks, the rules for what the agent may do without asking, and 1 to 500 tasks (title, optionally a reference such as a ticket number, and a description).
- **Flow** (`create_task_list`, `next_task`, `finish_task`, `note_task`): `next_task` reserves the next open task for two hours (`for update skip locked`: two agents never get the same one; an expired reservation counts as open again) and returns the instruction and rules with it. `finish_task` reports `done`, `needs_input` (parked, the question is in the note) or `failed` (with a reason); the agent then continues with the next one. Every step is recorded in the list's log.
- **Questions**: the person answers parked tasks on the web under **"Tasks"** (or the agent via `answer_task`); the task is open again and comes back from `next_task` with the answer.
- **Closing** (`close_task_list`): builds a Markdown report from the tasks and the log (done, waiting for the person, failed, not done, log), stores it with the list and returns it. After that the list is read-only.
- **Permissions**: a list belongs to the account that created it (RLS, tables `public.task_lists`, `task_items`, `task_log`); only that account changes it, admin/supervisor may read it. Read-only tokens may use `list_task_lists` and `task_list_status`.

### Sources for study material (book, edition, page)

- **Book**: a document from a book names its title and edition (`book` in `add_knowledge`/`update_knowledge`, both required; columns `book_title`, `book_edition`, migration 0065). Everything else carries its source in the title.
- **Pages**: the printed pages are markers in the text (`<!-- page 18 -->`, also "Seite", "página", "p.", "S."). From these the server derives the pages for every passage (`internal/source`), across passage boundaries too; splitting, partial edits and versions need nothing special for this.
- **Output**: search hits name the book and pages (`source`, on the web next to the hit), `read_knowledge` and the document view name the book, and the passages on the web their pages.
- **`list_books`** (read-only, also `GET /api/v1/books`): the books of the visible documents with their counts, so a new import uses the same title and edition. Only someone allowed to see a document from a book sees that book.

### Scan import (scanned PDFs and photos)

- **Upload** (web, page "Scan import", `POST /api/v1/imports`): up to 20 files of one work (PDF, JPEG, PNG, TIFF, WebP, BMP; 64 MiB each, 256 MiB in total) in the desired order, with a source: a book (title, edition, printed number of the first page, chosen from `list_books`) or a title that names the source. Plus the departments for the resulting document.
- **Reading in the background**: page by page; a PDF page with its own text layer (Adobe Scan and other scanner apps produce one) keeps that text, otherwise Tesseract with medium word confidence. Photos are rotated upright according to their EXIF orientation; an uncertain (below 80 %) or fragmented recognition (fewer than 6 words per line, typical of uneven lighting) is repeated with a local threshold and the better result is kept. Typical formula errors (H20, S04, H,O, an arrow read as ">") are corrected, but only where the result is a valid formula; pages with formulas are flagged for comparison with the image. Measurement and tooling: `scripts/ocr-eval`. Words hyphenated at the end of a line are joined, lines merged into paragraphs, recurring headers, footers and page numbers removed. Every page gets an image for viewing. At most 300 pages per import; an aborted run is retried up to three times.
- **Review**: image and text side by side; pages below 70 % confidence are flagged. Correct the text, set the printed page number individually, leave pages out — on the web or by the agent (`read_import` with the page image, `update_import_page`).
- **Saving** (web or `finish_import`): one document with page markers (`<!-- page N -->`), the book as its source, Markdown, the original files as attachments; without the agent's own split, it is cut at paragraphs and pages. Afterwards the import's page images and copies are removed.
- **Permissions**: an import belongs to the account that uploaded it (RLS, tables `public.imports`, `import_files`, `import_pages`, migration 0066); not even admins see it. The background run finds work only through `knowledge.claim_import()` and then works with the owner's permissions. Read-only tokens may use `list_imports` and `read_import`.

### Handbook

- **For people**: the **?** at the top right opens the handbook over the application (Carbide component `cng-reader`): a table of contents that follows along while reading, full-text search with a hit list and highlighted matches, illustrations. 14 chapters covering all features, with one running example throughout (the operations lab of a methacrylic acid plant: shift handover, plant trial, column change, goods receipt, commissioning of a lean-air unit). German and English; other languages show English.
- **For agents**: the same texts as the MCP resources `knowledge://handbook/de` and `knowledge://handbook/en` and through `read_handbook` (table of contents, search, single section), so an agent can explain features in the user's language and point to the chapter.
- **Source**: Markdown per language in `backend/internal/handbook/content/<language>/`, illustrations as SVG per language; REST `GET /api/v1/handbook?lang=` and `/api/v1/handbook/images/{name}`.

### Projects

- **Project** (`set_project`, `list_projects`, `delete_project`): a key (the same as for working memory, e.g. `TK`, case-insensitive), name, description, repository, ticket project and up to 20 departments its documents live in. `set_project` creates a project or changes only the fields sent. Every account may read (a project contains only names and links); every account may create, but only the creator or admin/supervisor may change and delete (RLS, table `public.projects`). Every change is in the audit log; deleting removes only the registration, not documents or memory.
- **`project_brief`**: everything for the start of a session in one call — the registration, the account's own working memory for the key (newest first, extends the entries like `recall`) and the most recently changed visible documents in the project's departments. Also works for an unregistered key (then only the memory). Read-only tokens may use `list_projects` and `project_brief`.

### Secrets (access keys for other services)

- **Purpose.** An agent can use a service such as a ticket system without storing the service credential in its client configuration. The account owner adds it under **My secrets** in the web app. The agent names the secret, and TK inserts the value into the outbound request. The MCP API does not expose an operation to retrieve the stored value.
- **Per secret**: name, purpose, the value (sealed with `KS_SECRETS_KEY` like the SMTP password, never shown again after saving), how it is inserted (a header, e.g. `Authorization: Bearer {secret}`, or a URL parameter) and **up to ten allowed hosts**. It is sent only to these, and without a port only to 443.
- **Visible and usable only by the owner**, not even by admins (RLS, table `public.agent_secrets`). Creating, changing and deleting only from a web session, never through a token.
- **Permission per token**: a token may use secrets only if its owner switches on **"Agent may use my secrets"** on the web (`use_secrets`, off by default, can only be set from a web session).
- **The call**: `https` only, allowed hosts only, methods GET, HEAD, POST, PUT, PATCH, DELETE, requests up to 1 MiB; the header carrying the secret and connection headers cannot be set. Redirects are returned, not followed (they could lead to another host). No proxy environment, 30 s timeout. Up to 1 MiB of the response is read and up to 100,000 characters returned, with the status and some headers; TK masks direct matches of the credential in the response. Encoded or transformed values may still appear, and the host allowlist does not restrict methods or paths within an allowed host. Use credentials limited to the actions the agent needs. For services on your own network with your own certificate authority: put its root certificate in `./certs` and set `KS_OUTBOUND_CA_FILE`.
- **SSH keys** (type "SSH key"): the private key (whole file, without a passphrase, sealed), the login user and the allowed machines (without a port only 22). The agent calls `ssh_with_secret` with the secret, machine and command; TK opens the SSH connection itself, runs the command and returns the exit code, stdout and stderr (up to 1 MiB each, timeout 60 s by default, at most 10 min). On the first connection TK remembers the machine's host key (`host_keys`, shown in the list as a fingerprint); if the machine later presents a different one, the connection is refused. Same token permission as for the web secrets; TK attempts to record the machine, user, shortened command, exit code, and duration in the audit log. The audit entry omits the output and key.
- **Audit log.** TK attempts to record uses and refusals after it loads the secret. The HTTP entry includes the secret name, method, host, path, status, and any failure reason. The audit write is best effort, so an external request can go through even if TK cannot write its audit entry. Creating, changing, and deleting stored credentials are audited in the same transaction as the change.

### Tickets

- **Linking** (`link_tickets`): a document names the tickets it belongs to (YouTrack IDs such as `TK-15`, case-insensitive). Whoever may change the document may change the links; whoever may see it may see them (RLS, table `public.document_tickets`). Every change is in the audit log under the document. `read_knowledge` shows the tickets in its first line; `documents_for_ticket` finds the visible documents for a ticket.
- **Hint for a resolved ticket** (`ticket_hints`, also in `project_brief` for the project's ticket project): with `KS_YOUTRACK_URL` and `KS_YOUTRACK_TOKEN` (server access with read permission, in `.env`) the backend checks every 15 minutes whether linked tickets that are still open have been resolved, and remembers their title and time (`knowledge.ticket_state`). A resolved ticket whose visible linked documents were all last changed before the resolution is a hint: "Record the decision?". It disappears as soon as one of those documents is changed or the link is removed. Without this configuration the links work, but there are no hints.
- **Back to the ticket**: the agent sets the link to the document in the ticket itself, e.g. as a comment via `call_with_secret` (see "Secrets").

### Documentation from the repositories

- **Mirroring** (`KS_FORGEJO_URL`, `KS_FORGEJO_TOKEN`, `KS_GITDOCS_SECRET`, `KS_GITDOCS_DEPARTMENT`, optionally `KS_GITDOCS_PATHS`): READMEs and decision records (default `README.md`, `docs/adr/*.md`, `doc/adr/*.md`, `adr/*.md`) from repositories on your own Forgejo become documents titled "`<repo>: <path>`" (Markdown) in the configured department; the owner is the oldest admin, and they are linked to the repository in the graph.
- **Trigger**: the repository's push webhook to `POST /api/v1/hooks/forgejo`, verified by its HMAC-SHA256 signature (`KS_GITDOCS_SECRET`); only pushes to the default branch count. Changed files are fetched through the Forgejo API (up to 1 MiB, UTF-8); removed files move their document to the trash. Forgejo's "Test delivery" (without commits) mirrors all matching files once. The sync runs after the response to Forgejo, with at most 200 files per push.
- **Read-only**: there is no way (web, REST, MCP) to change the title or text of a mirrored document or to delete it, not even for admins — a database trigger refuses it, and the response names the repository as the place to make the change. Only the sync itself may do it. Approval and departments remain changeable; a document moved to the trash by the sync is permanently removed like any other. Where a document comes from (repository, path, commit) is recorded in `public.document_sources`.

### Finding knowledge

- **Hybrid search**: vector search (meaning) plus full-text search (words), merged with Reciprocal Rank Fusion. Hits are individual passages with a source citation (`document_id`, `chunk 3 of 12`, score, vector distance).
- **Reranking** (optional, off by default): a cross-encoder (`BAAI/bge-reranker-v2-m3` in a second TEI service) reads the query and passage together and reorders the fusion's best hits; the hit then also carries `rerank_score` (0 to 1). If the service is slow or off, the fusion's order stands; search never fails because of the reranker.
- **Filters**: department (include/exclude), status (`approved`/`pending`/`rejected`), validity (`current`/`expiring`/`expired`/`invalid`/`lapsed`), with or without attachments.
- **Best hit included**: `search_knowledge` with `include_best_document: true` returns the first page of the best hit as `read_knowledge` would return it, saving the follow-up call.
- **Query cache**: a query's vector depends only on its text; the last 512 are kept in memory, so a repeated query does not need the embedding service.
- **Search by document ID**: a bare UUID as the search term returns the document directly.
- **Read a document in full** (`read_knowledge`, page by page up to 100,000 characters, with index and graph status) and **browse all visible documents** (`list_knowledge`, without a search term).
- **Relationship graph** (GraphRAG): `explore_relationships` follows connections over several hops starting from a name (person, company, contract, event …), filtered to visible documents. Each document has a relations view in the front end.
- **Search history** per user (the last 8 terms with their hit counts) and search statistics for admins (search terms per day and channel web/MCP, anonymous, kept for 400 days). In addition, for each search, the anonymous quality of the best hit (hit count, smallest vector distance, full-text yes/no, best document) as the basis for the curator's gap analysis; written in the background, without user or time of day.

### Who may see and do what

- **Departments** are project/topic categories; every document belongs to at least one (several are possible). Nothing is saved without a department.
- **Groups** are sets of people and are attached to departments; members of an attached group see the department's documents.
- Special departments: `public` (visible to every signed-in user) and `unassigned` (documents without a department, visible only to admin/supervisor, with a list of its own for cleaning up).
- **Roles**: `admin`, `supervisor`, `user1`, `user2`. Admin/supervisor see everything; only the creator or admin/supervisor may change and delete.
- **Enforced in the database** (row-level security), not just in application code: MCP and REST decide identically.
- **Security alerts**: a user whose searches repeatedly come close to material they may not see (shadow query, threshold 3 hits in 24 h) shows up as an alert for admins.

### Accounts and access

- **Login with a user name** (internally a pseudo e-mail address), password reset by an admin with a forced change at the next login.
- **Personal access tokens (PAT)**: every user creates their own tokens; a token acts **as that user** (same role, same groups). Optionally with an expiry date and the scopes `read` / `write`, and per token the switch **"Agent may save without asking"** (`trusted_write`): then the agent needs no consent when writing (see "Writing over MCP"); every change is still recorded in the audit log, and with the approval requirement on, a document still waits for approval. Only a person signed in on the web can set or clear it, never a token itself; every change is in the audit log. On creation, a file `knowledge-token.txt` (endpoint + token) is downloaded so an agent can find it. Tokens can be revoked.
- **Rate limits** for reading, writing, individual MCP tools and login (per IP and user name); configurable via `KS_RATE_LIMIT_*`.

### Operations and administration (admin interface)

- **Dashboard**: activity, search statistics, audit statistics, storage (disk, database, files), backup status and **response times**: for each MCP tool and for each step of search (`search.embed`, `search.embed_cached`, `search.db`) and indexing (`index.embed_batch`, `index.graph`), the count, median, 95th percentile and maximum of up to the last 500 calls since the server started, slowest median first. In memory only, without search texts, users or titles; `system_overview` returns the same figures over MCP.
- **Curator** (admin and supervisor): checks the collection at the configured interval (default 24 h) and reports documents without a department, search passages or relations, expired and soon-to-expire documents, abandoned drafts and rejections, oversized and badly split documents (split by length rather than topic, chunks containing only a heading, an introduction torn away from its list). Possible duplicates: documents that share several passages almost word for word (from the chunk vectors; shared boilerplate does not count), with the passages side by side; the curator never merges. Plus references between documents (graph entity of type `document` or a UUID in the text): target deleted, in the trash or invalid, reference by title instead of UUID, old `okf://` addresses. Never changes a document. Its own page with filters by severity and kind, comparison with the previous run (new, unchanged, resolved), history of open findings and export as Markdown and JSON. An admin mutes a finding with a reason and an end date (at most one year, recorded in the audit log under the document). Knowledge gaps: searches by people and agents, grouped by their words in any order; a group that was searched often and whose best hits are weak (median vector distance above 0.50, or no hit by meaning) is listed with its frequency, period, channel and most frequently top-ranked document (period 7 to 365 days). An admin decides per group: missing (with a ticket or assignment), not found (adjust the document) or does not belong in TK (does not show up again); reversible, recorded in the audit log. Search texts are masked before saving (tokens, keys, passwords). Can be switched off in the settings; then it does not run and shows nothing.
- **Censor** (command `backend/cmd/censor`, runs outside the server with a read token): measures search against a hand-maintained gold set of real questions (per instance `censor/goldset-<instance>.yaml`, not in the repository; template `censor/goldset.example.yaml`). `eval check` reports orphaned and invisible expected documents, `eval run` measures Recall@1/3/10, MRR, false positives and response time per category and stores the result with the TK version, `eval diff` compares two runs question by question. Each run records how the instance ranked (vector cutoff, reranking on or off, from `GET /api/v1/version`); `eval diff` points out a changed ranking, so runs with and without reranking can be compared. Its searches do not count towards search history, statistics or gap analysis. The vector cutoff is configurable for measurement (`KS_SEARCH_VECTOR_MAX_DISTANCE`, default 0.55). `censor links` checks all external URLs and DOIs in the documents from outside (never the server itself): status code, redirects, DOIs against doi.org; internal addresses and pages behind a login or bot block count as not checkable, connections to private addresses are blocked, with 2 s between requests per host.
- **Audit log**: who did what to which document/department and when, with a change view (line diff) and origin (web/MCP).
- **Administration** of users, groups, memberships, departments, tokens.
- **Settings**: approval requirement, company name (header), default language.
- **Status endpoint for monitoring**: `GET /api/v1/status` (its own token `KS_MONITOR_TOKEN`, for this endpoint only) responds with 200 or 503 with the reasons: database, local backup (younger than 36 h), off-site copy, embedding service. Without a token the endpoint does not exist.
- **Notifications by webhook** (admin only, dashboard tile "Notifications"): a background run checks every minute and reports to a webhook address (Slack, Mattermost, a Teams workflow or your own program) when the backup fails or is overdue, the off-site copy is stuck, the database or embedding service does not respond, documents wait too long for approval (threshold in hours), documents are about to expire (threshold in days) or accounts show a suspicious search pattern. A problem is reported once (after lasting 2 minutes), repeated after a day while it persists, and reported as "resolved"; a restart does not report anything twice. The message is JSON (`text`, `event`, `state`, `instance`, `time`, `details`) and optionally signed with `X-TK-Signature` (HMAC-SHA256 over `<timestamp>.<body>`). The address and signing key are stored sealed in the database (`KS_SECRETS_KEY`) and never shown again; the messages name no accounts and no document titles, only numbers. Test message and delivery log (the last 200, with channel) in the dashboard.
- **Weekly digest** (event `digest`, subscribable per channel, webhook and e-mail): once a week, on a configurable weekday from a configurable hour (server time, default Monday 8 a.m.), a message with the new and changed documents of the last 7 days, in total and per department (the ten most active), the documents expiring within 14 days, those waiting for approval and the curator's open findings. Like the other messages, numbers only, no accounts and no titles; department names appear next to their numbers. At most one every 6 days, even after a restart; a failed delivery is retried after 5 minutes. The figures come from the function `knowledge.digest_counts` (`ks_app` only).
- **Notifications by e-mail** (admin only, in the same dashboard tile): a second, independent channel with the same events, thresholds and repeat rules. SMTP access per instance in the dashboard: server, port, connection (STARTTLS, TLS, or unencrypted on a trusted network), user, password, sender and up to 10 recipients. The password is stored sealed in the database (`KS_SECRETS_KEY`), never shown again and never sent unencrypted (with "no encryption" the server refuses a user and password). Like the webhook, the e-mails name no accounts and no document titles, only numbers. Each channel keeps its own state; a failed channel does not hold up the other.
- **Backups**: daily at 03:00, verified (checksums, readable dumps), retention 7 days / 4 weeks / 6 months. Secrets (`.env`, database keys) only sealed (AES-256-GCM) in the set. **Off-site copy**, encrypted (`rclone crypt`), to S3-compatible storage or SFTP, with verification, retries every 15 minutes, retrieval (`ks-backup pull`) and restore drill (`just backup-drill`).
- **Languages**: German, English, Spanish (interface, error messages with a stable code, welcome document).

### MCP interface (82 tools)

| Area | Tools |
|---|---|
| Search and read | `search_knowledge`, `read_knowledge`, `list_knowledge`, `explore_relationships`, `list_knowledge_versions`, `read_knowledge_version`, `list_books`, `read_handbook`, `list_tools` |
| Write | `add_knowledge` (also several at once), `update_knowledge`, `patch_knowledge` (partial edit), `restore_knowledge_version`, `delete_knowledge` (to the trash), `list_trash`, `restore_knowledge`, `purge_knowledge`, `purge_document_versions` |
| Working memory (private) | `remember`, `recall`, `list_memory`, `forget`, `promote_memory` |
| Task lists | `create_task_list`, `list_task_lists`, `task_list_status`, `next_task`, `finish_task`, `note_task`, `answer_task`, `close_task_list` |
| Projects | `project_brief`, `list_projects`, `set_project`, `delete_project` |
| Secrets | `list_secrets` (names only), `call_with_secret` (request through TK), `ssh_with_secret` (command over SSH through TK) |
| Tickets | `link_tickets`, `documents_for_ticket`, `ticket_hints` |
| Scan import | `list_imports`, `read_import`, `update_import_page`, `finish_import` |
| Attachments | `upload_attachment`, `list_attachments`, `read_attachment`, `delete_attachment` |
| Validity | `set_knowledge_validity`, `expiring_knowledge`, `invalid_knowledge` |
| Approval | `approve_knowledge`, `reject_knowledge` |
| Departments | `list_departments`, `create_department`, `update_department`, `delete_department`, `assign_document_to_department`, `unassign_document_from_department`, `list_orphaned_knowledge`, `attach_group_to_department`, `detach_group_from_department` |
| Groups and accounts | `list_groups`, `create_group`, `rename_group`, `delete_group`, `list_group_members`, `add_group_member`, `remove_group_member`, `list_users`, `create_user`, `update_user`, `delete_user` |
| Operations (read-only) | `read_audit_log`, `system_overview`, `security_alerts`, `backup_status`, `curator_findings`, `curator_gaps`, `read_settings`; writing: `update_settings` |

Deliberately **not** available over MCP: passwords, tokens, backup credentials, and no stored secret in plain text (`call_with_secret` inserts it itself, see "Secrets"). A document with injected text must not be able to lure an agent into account or access actions. A newly created person can only sign in once an admin sets their first password on the web.

All tools are annotated as read-only or destructive. On `initialize` the server sends a short instruction that points the agent to the **"Agent Guide"** document first, followed by the tools by category, generated from the registry.

**Finding tools**: every tool belongs to one of 15 categories (Search and reading, Writing, Approval and validity, Trash, Attachments, Groups and people, Departments, Operations, Working memory, Projects and tickets, Task lists, Books and scan imports, Secrets, Accounts and settings, Help); its description starts with it, e.g. "[Task lists]", so a client that loads only names and searches by keyword finds it. If a tool lacks a category, the server does not start. `list_tools` shows the tools by category with one sentence each, only those the token may use given its role, scope and secrets permission, and counts the rest. `project_brief` starts with the running version (commit) and names the tools that are new since this account's last brief, once (migration 0067). The session ID (`Mcp-Session-Id`) the server issues on `initialize` carries a fingerprint of the tool list; if an update changes the tools, an old session gets HTTP 404, and per the MCP specification the client must reconnect, fetching the new list as it does. An update without new tools leaves the sessions valid. If an agent calls a tool that does not exist, the response advises it to reconnect: a client loads the tool list when connecting and otherwise does not know about the new tools after an update.

**Agent Guide as a resource and prompt**: besides the tools, the server offers MCP resources (`resources/list`, `resources/read`) and prompts (`prompts/list`, `prompts/get`) and announces both on `initialize`. At the fixed address `knowledge://agent-guide` an agent reads the Agent Guide in full in one call, without searching and without pages; the prompt `agent-guide` loads it into the conversation together with the instruction to follow it. Every read looks for the exact title "Agent Guide" (as seeding does), with the caller's permissions; if there are several, the oldest approved, valid one applies. If it is missing, invisible, only a draft or expired, the server responds with a clear error (`-32002`, resource not found), never with an empty resource. Reading needs the `read` scope. The instruction on `initialize` names the resource first; clients without resources look for the guide as before with `search_knowledge` and read it with `read_knowledge`. The protocol version is negotiated: a supported one (2024-11-05, 2025-03-26, 2025-06-18, 2025-11-25) is accepted, otherwise the server responds with 2025-06-18. Further fixed documents can be added as resources.

**Prompt library**: recurring procedures ("Build a release", "Book time on a ticket") are ordinary documents whose title starts with **`Prompt:`**. Every approved, valid one the caller may see appears in `prompts/list` and thus in the MCP client's prompt menu; the name is derived from the title ("Prompt: Build release" → `build-release`), the description from a first line starting with `>`. Placeholders in the text become arguments: `{{name}}` is required, `{{name|default}}` optional with a default. `prompts/get` returns the text with the values filled in and names the `document_id`; if a required argument is missing, the server responds with an error naming it. A procedure is maintained like any document (web or agent, versions, departments decide who sees it). At most 200 are offered.

---

## 2. Architecture

```
Browser ──┐                          ┌─ Supabase stack (self-hosted)
          ├─►  Go backend  ──────────┤    db (Postgres 17 + pgvector, RLS)
AI agent ─┘   /mcp, /api/v1/*        │    auth (GoTrue), storage, api-gw (Envoy), …
              web UI embedded        ├─ embeddings: Text Embeddings Inference, BGE-M3 (CPU, 1024 dim.)
                                     ├─ reranker (optional, profile "reranker"): TEI, bge-reranker-v2-m3
                                     ├─ graph-db: Postgres 16 + Apache AGE (separate service)
                                     ├─ migrate: applies migrations, runs before the backend
                                     └─ backup: backup, off-site, restore
```

- **Backend (Go)** is the protocol and intelligence layer: MCP server, REST API, authentication, ingest, search, graph, audit, rate limits. The built front end is embedded in the binary.
- **Database**: the backend connects only as the restricted role `ks_app` (no schema changes, no access to `auth.users`). Only the `migrate` container knows the owner's password. If the schema is behind the binary, the backend exits with a hint to run `migrate`.
- **Graph** is derived data: the main database is the single source of truth, and the graph can be rebuilt from it. There the backend uses the role `ks_graph`, which may only run `cypher()` on the graph `knowledge`.
- **Front end**: Angular with Carbide NG (`@odinscode/carbide-ng-*`), embedded in the backend binary. Pages: sign-in, home page with global search, knowledge list (filters, sorting, upload, original file view, approval/rejection), document page (text, editing, attachments, relationships), trash, admin (dashboard, curator, users, groups, departments, tokens, audit, backups, storage).

---

## 3. How it works

### A request

1. The client sends `Authorization: Bearer <PAT>` (agent) or a session cookie (browser).
2. The backend checks the token, mints a short-lived JWT (5 minutes by default, `KS_TOKEN_TTL`) with the user's identity and opens a transaction in which `request.jwt.claims` is set.
3. Every query runs in this transaction. **The database** decides on visibility and write permissions (RLS); the backend does not filter afterwards.
4. Every write action ends up in the audit log.

### Writing over MCP (`add_knowledge` / `update_knowledge` / `patch_knowledge`)

The server does not split text and does not extract entities; the writing agent does that, because it understands the text. The server only enforces the mechanics:

1. The agent supplies `title`, `departments`, the text with its **chunk split**, **`entities`**, **`relations`** and a **`preflight`**. Several documents go in **one** call as a list `documents` (up to 20, one preflight for all); each is checked and saved individually, a faulty one does not hold up the others, and the response gives the ID or the error for each document.
2. It sends the text **once**, in one of three forms: `text` with a line consisting only of `<<<chunk>>>` at every chunk boundary (recommended; the marker lines are removed and not stored); or only `chunks` (the text is their concatenation); or, as before, both, in which case the chunks, joined without separators, must reproduce the text **character for character**. `text` without markers and without `chunks` is rejected (a single-passage document goes as `chunks: ["…"]`). No chunk may be empty or longer than 800 characters (`KS_MAX_CHUNK_CHARS`). One topic per chunk; a heading stays with its content.
3. **Preflight** consists of three statements that must be true: chunks checked, all sources read in full, the user has consented. The consent applies to a **summary** (title, one to three sentences, department, number of passages), not to the full text: that way the agent does not write the document into the chat a third time. A token with **"Agent may save without asking"** does not need the consent at all; the agent learns this on `initialize` and tells the user afterwards what it saved.
4. In **one** transaction, the document, the chunks (still without vectors), the department assignment and a job in the **index queue** (`knowledge.index_job`) are written. For `update_knowledge` the old text is archived as a version first. The server then responds immediately with `document_id` and `index_status: indexing`, regardless of the text length.
5. A background run in the backend has BGE-M3 embed every chunk (in batches of up to 32, each batch saved immediately, without silently truncating long input) and then writes entities and relations to the graph. Until then, search finds the document by its words and by ID, just not yet by meaning; `read_knowledge` reads it in full.
6. The outcome is recorded per document as `index_status` (`indexing`, `ready`, `failed`) and `graph_status` (e.g. `ok`, `failed`) with a detail text, visible in `read_knowledge` and `GET /api/v1/documents/{id}`. If the graph fails, the document is still saved and searchable.

The queue lives in the database and survives a restart; a job started before a crash runs again at startup. If the embedding service is unreachable, the job stays put, counts the attempt, records the error (on the document too) and is retried with increasing intervals (10 s to 30 min), with no upper limit: a document is never lost. A graph error is retried up to six times and then recorded as `failed`. If the service permanently rejects a single chunk (too many tokens), the others get their vectors and the document gets `index_status: failed` with the chunk's number. A newer change to the same document replaces a job that is still open (generation counter); a superseded run no longer writes anything, so a vector of the old text never ends up next to the new one. If the newer change brings no entities of its own (a correction on the web, restoring a version), those of the open job are kept.

**Partial edits** (`patch_knowledge`): instead of sending the whole document again, the agent names only what changes — replace chunks, insert before them, delete or append, each with the number from `read_knowledge`. All changes in one call refer to the stored state; their order does not matter. The server builds the new chunk list in the same locked transaction as any change (version archived, a rejection becomes a resubmission, index queue) and checks it like any split; afterwards every chunk except the last ends with a line break. Title, content type and graph links stay unless the agent sends new ones. Documents whose chunks overlap (split by the server itself) cannot be changed by number; a one-off `update_knowledge` with the agent's own split fixes that.

**Hint about similar documents**: after saving, `add_knowledge` searches with the title and the beginning of the text for visible documents whose passages are very close (vector distance at most 0.30) and names up to three in the response (`similar`). Only a hint, never a rejection; whether it is the same point is up to the agent. The search does not count towards search statistics or gap analysis, takes at most 2 seconds and costs nothing if it fails. Until a new document is embedded, it finds documents by their vectors; the new one itself is excluded.

On **every** change (update, patch, restore), a chunk whose text has not changed (whitespace at the edges does not count) keeps its vector; only new and changed chunks are embedded. A small correction is therefore immediately findable by meaning again.

The Agent Guide describes the quality rules the server does not check: document size ("one point, self-contained"), searching before creating instead of duplicating, correcting instead of deleting and recreating, saving failures too, source links in the relevant chunk.

### Writing in the browser

- **Text** is saved as above (through the same index queue); without an agent, the server splits it with a paragraph-aware algorithm (`KS_CHUNK_SIZE` 1000 characters, overlap 150).
- **File uploads** are only stored and displayed (see above). They only become searchable once an agent adds the content as text. `reindex` endpoints repair old documents without stored chunks using the algorithm.

### Search

1. The query is embedded.
2. The database function `knowledge.search_chunks` runs in the user's transaction and performs two searches: vector neighbours (pgvector, HNSW) and full text (tsvector, GIN). Each fetches a candidate pool (5 times the limit, at least 50). Chunks still waiting for their vector in the index queue are found only by the full-text search.
3. Both rankings are merged with **Reciprocal Rank Fusion** (k = 60). There is no hard distance threshold, only the soft rank.
4. Visibility (`visible_document_ids`), status, validity and department filters already apply inside the function.
5. **Reranking** (only with `KS_RERANK_URL`; otherwise the step is skipped and everything stays as before): the function then returns at least the best `KS_RERANK_TOP_N` (default 40) fused hits; outside the transaction, the cross-encoder (TEI's `/rerank`, title plus passage, in batches of up to 32, concurrently) scores each against the query, they are sorted by that score (on ties and below the top, the RRF order applies) and cut to the limit. `score` remains the RRF value, `rerank_score` is added (MCP text and REST). If the service exceeds `KS_RERANK_TIMEOUT` (default 1500 ms), responds with an error or with something unusable, the RRF order applies; the log reports this once per outage and again once it works. The service runs in the Compose profile `reranker` (same TEI image as `embeddings`, its own volume, internal network only); its model is not in the offline bundle.
6. A **shadow query** checks whether the query comes close to chunks the user may not see; such hits create security events, which are aggregated into alerts. The user is not told.

### Graph

Entities (name, type as free text) and relations are attached to the source document. A document is linked with the reserved ID `self`; a reference to another document is an entity of type `document` with that document's UUID. `explore_relationships` runs as a multi-hop traversal and shows only what belongs to visible documents.

### Lifecycle of a document

```
created ──► (pending ──► approved | rejected ──► correction ──► pending)
   │
   ├─ change ──► old version archived ──► optionally restored
   ├─ valid_until reached / marked invalid ──► out of ordinary search
   ├─ last department removed ──► "unassigned" (admin/supervisor only)
   ├─ deleted ──► trash ──► restored
   └─ permanently removed (admin/supervisor or after trash_retention_days: row, file, graph edges)
```

### First start and operation

- At startup `migrate` runs (migrations 0001–0068, embedded, tracked in `public.schema_migrations`), then the backend.
- As soon as an admin exists, the backend seeds two documents: the **Agent Guide** (English, for agents) and the **welcome document** (for people, in the instance language). `KS_BOOTSTRAP_ADMIN_*` creates the first admin. On every start it brings both up to the shipped version unless someone has edited them by hand; the curator reports a document edited by hand (`seed_outdated`), and the shipped version is available at `knowledge://shipped/…`.
- Health check: `GET /healthz`.
- An agent is connected with `claude mcp add --transport http <name> https://<host>/mcp -H "Authorization: Bearer <PAT>"`.

---

## 4. Deliberate limits

- No quality check of content, title or structure and no automatic merging of duplicates; both are the writing agent's job. `add_knowledge` names very similar documents only as a hint (see "Writing over MCP").
- No server-side LLM extraction: entities, relations and chunk boundaries come from the agent.
- No management of passwords, tokens, secrets or backup credentials over MCP; secrets are only used over MCP, never read or created.
- Trash: deleting moves a document to the trash (invisible to everyone, admins included; restorable by the creator, admin and supervisor). The admin/supervisor removes it permanently right away, or an hourly run does after `trash_retention_days` (default 30, configurable, 0 = immediately). Deleting individual attachments remains permanent. Restoring puts a document back unchanged; if its department was deleted, it ends up in "orphan".
- Encryption of data at rest (disk) is the operator's responsibility; TK secures the application and API (sign-in, RLS, rate limits, TLS at the upstream proxy).
- Mixed PDFs (text pages and scanned pages): existing text counts as the whole document; it is not supplemented with OCR.
- XLSX preview: cells with wrapped text that exceeds the row height can overlap the row below.
