# Connecting AI agents

An agent connects to The Knowledge over Streamable HTTP at `https://your-tk-host/mcp`.
Its personal access token identifies the TK account it works for. Start with a token
that has only the access the agent needs. Once connected, try the
[first session walkthrough](FIRST-SESSION.md) or browse the
[full tool list](../FEATURES.md#mcp-interface-82-tools).

## First connection

1. Sign in to the web front end as a person and create a personal access token (PAT)
   under **Tokens**. A PAT acts **as that user**. The account's role and groups set
   its document access, and the token can carry additional restrictions.
   Optional: an expiry date, the scopes `read`/`write` (admin/supervisor) and the
   switches **"Agent may save without asking"** and **"Agent may use my secrets"**.
   The plain-text token is shown only once and downloaded at the same time as
   `knowledge-token.txt`: MCP endpoint, token, instructions in English for the agent and,
   if the bundled proxy provides one (`/ca.crt`), the root certificate of your own
   certificate authority. The fixed file name is deliberate: an agent can look for it
   by name.
2. Configure the endpoint and bearer token in your MCP client. You can also give
   the setup file to a trusted agent that can edit its local client configuration.
   Treat `knowledge-token.txt` like a password. Remove the file when setup is complete.
   For example, with [Claude Code](https://code.claude.com/docs/en/mcp):

   ```bash
   claude mcp add --transport http knowledge https://your-tk-host/mcp \
     --header "Authorization: Bearer <PAT>"
   ```

   Replace the example host and `<PAT>`. The client needs network access to TK
   and must trust its TLS certificate. For the bundled local CA, see the
   [installation guide](../QUICKSTART.md#installing-by-hand). The same PAT also works
   for the REST API under `/api/v1/*`.
3. Start a new client session. Ask the agent to find the **Agent Guide** and tell
   you which source it used. On `initialize` the server sends `instructions` to the client
   (`backend/internal/mcp/mcp.go`): read the **Agent Guide** first — as the MCP resource
   `knowledge://agent-guide` or the prompt `agent-guide`, or else via
   `search_knowledge` — then the tools by category, generated from the tool registry
   (`backend/internal/mcp/catalog.go`) so they never go stale. Deliberately in English and
   generic: the agent need not be Claude Code, nor belong to the same deployment.
   If the token has the "without asking" switch on, the instructions say so too.

## The Agent Guide

As soon as an admin exists, the server seeds two documents at startup: the
**Agent Guide** (in English, for agents) and the **welcome document** (for people, in the
instance language). The guide's template is
[`backend/onboarding/agent-guide.md`](../backend/onboarding/agent-guide.md): when the agent
asks, what a good document looks like (one point per document, sources in the chunk,
entities and relations), partial edits instead of new documents, working memory. It is
seeded when no document with that title exists yet, cut into passages at its headings.
On every start the server brings both documents up to the shipped version unless someone
has edited them by hand (`backend/internal/seed/sync.go`, migration 0068): the old
version stays in the history. A document edited by hand is left alone; the curator reports
it (`seed_outdated`), and the shipped version is available for comparison at
`knowledge://shipped/agent-guide` or `knowledge://shipped/user-guide/<language>`. Whoever
updates the document after that has made a decision, and their text stays through later
versions. `scripts/seed-onboarding-doc.sh` (`just seed-onboarding-doc`, admin PAT) loads
the text by hand.

## The MCP tools

82 tools, each annotated as read-only or modifying and assigned to a category that its
description starts with; `list_tools` shows them by category, only those the token may
use. The full table is in
[`FEATURES.md`](../FEATURES.md#mcp-interface-82-tools). The most important ones:

| Tool | Purpose |
|---|---|
| `search_knowledge` | hybrid search (meaning + words) over the visible documents, hits with their source |
| `read_knowledge` / `list_knowledge` | read a whole document (page by page) / browse all visible documents |
| `add_knowledge` | create one or up to 20 documents; the agent supplies the split, entities, relations and preflight; names very similar existing documents |
| `patch_knowledge` | partial edit by chunk number (replace, insert, delete, append) |
| `update_knowledge` | replace a whole document |
| `project_brief` | at the start of a session: project, own memory and recently changed documents in one call |
| `remember` / `recall` | the agent's private working memory per project, without asking |
| `create_task_list` / `next_task` / `finish_task` | work through a list, check ticket refs in YouTrack before work, verify completion and measured time booking, park conflicts, finish with a report |
| `read_import` / `finish_import` | check scanned pages TK has already read (with the page image), correct them and save them as a document with book and pages |
| `explore_relationships` | follow the relationship graph over several hops |
| `call_with_secret` | have TK send an HTTPS request with a stored credential to an allowed host |
| `ssh_with_secret` | have TK authenticate to an allowed SSH host with a stored key |

### Access and data handling

- TK's tools return secret metadata and request results. The secret store has no
  tool for retrieving raw credentials. A response from an HTTPS service can still
  contain sensitive data, so use trusted destinations and narrowly scoped credentials.
  See [credential storage and request limits](../FEATURES.md#secrets-access-keys-for-other-services).
- The model provider used by your client may receive text the agent reads from TK.
  Use a local client and model when the content must stay on your own infrastructure.
- Start with secret access disabled. When you enable it, the destination credential's
  permissions determine what it can do on the allowed host.

A new tool gets exactly one entry in the registry
`backend/internal/mcp/tools.go` (definition, annotation, handler); the definition and
handler live in the file for its area.

## Format and permissions (short)

- **Required:** title, text with the agent's chunk split (marker `<<<chunk>>>`
  or `chunks`, at most 800 characters each), at least one department, `entities` and
  `relations` (an empty list is allowed), preflight. `content_type: text/markdown` makes
  the front end render Markdown; entity and relation types are free text.
- **Files** (PDF, DOCX, XLSX, PPTX, images) are uploaded by a person in the browser or by
  the agent via `upload_attachment`; they only become searchable once the agent enters the
  content as text (`read_attachment` helps with that).
- **Visibility:** every document belongs to at least one **department**; groups are
  attached to departments, and their members see those departments' documents. Everyone
  signed in sees `public`. The creator and admin/supervisor may edit and delete. This is
  enforced in the database (row-level security), so MCP and REST decide the same way.
