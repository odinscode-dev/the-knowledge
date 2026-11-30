<h1 align="center">The Knowledge</h1>

<img src="assets/knowledge-hero.jpg" alt="The Knowledge. A blue-lit archive of linked glass documents." width="100%" />

<p align="center">
  <strong>Shared memory for your team and its AI agents.</strong><br />
  Keep the decision, the reason, and the source on a server you control.
</p>

<p align="center">
  <a href="#get-started"><strong>Get started</strong></a> ·
  <a href="docs/FIRST-SESSION.md">Try a first session</a> ·
  <a href="#documentation">Explore the docs</a>
</p>

---

> **“Why did we postpone the rollout?”**
>
> The answer might be in last week's meeting notes, a runbook, or a chat that nobody
> has open anymore. In The Knowledge (TK), you can find the decision and read the
> passage that explains it. Your AI agent can look up the same passage in a new
> session, using the access you gave it.

TK is a self-hosted knowledge base with a web app for people and a Model Context Protocol
(MCP) server for agents. Put procedures, decisions, incident reports, and reference material
in one place. A person can find them in the browser. An agent can retrieve the source, propose
an update, or pick up its own work in a later session.

## What changes when your agent can remember

| When you need to… | The Knowledge gives you… |
| --- | --- |
| **Find the reason behind a decision** | Search that combines meaning and exact terms, with results linked to the document and passage. Scanned books can carry edition and printed page numbers. |
| **Resume a project tomorrow** | A project brief with recent documents and private working notes. Decisions worth sharing can become documents in the team's knowledge base. |
| **Keep a draft or a restricted document where it belongs** | Department and group access enforced by PostgreSQL row-level security, plus approval, version history, and validity dates. |
| **Let an agent work with a service you already use** | An opt-in credential store. TK adds a stored credential to an outbound request to a permitted host, so the MCP tool does not have to return the stored value. |

Over time the curator flags possible duplicates, stale documents, broken references, and
gaps in search results for a person to review. Operators get verified backups, optional
encrypted copies to S3-compatible storage or SFTP, and a restore drill that tests the
way back. See the [feature reference](FEATURES.md) for the full set.

## Get started

- **Install from a checkout.** On an internet-connected Linux x86-64 host with Docker,
  run `git clone https://github.com/odinscode-dev/the-knowledge.git`, then
  `cd the-knowledge && ./scripts/install.sh --online`. GitHub Actions builds the
  TK images; the first start downloads the embedding model. See
  [Run from a checkout](docs/DEVELOPMENT.md#run-from-a-checkout) for details.
- **Install a bundle.** If you already have a `the-knowledge-<date>.tar.gz` bundle,
  start with the [installation guide](QUICKSTART.md).
- **Try it on a running TK instance.** [Your first session](docs/FIRST-SESSION.md) has
  a sample decision, a prompt, and a second-session check. You can also try the
  same search in the browser.

## How it works

```mermaid
flowchart LR
    Team["Team · web app"] --> TK["The Knowledge · Go"]
    Agent["AI agent · MCP"] --> TK
    TK --> DB["PostgreSQL · permissions and content"]
    TK --> Search["Local BGE-M3 · embeddings"]
    TK --> Graph["Apache AGE · relationships"]
```

The web app and MCP use the same user identity model. An agent connects with a
revocable personal access token and inherits the account's document visibility.
TK uses PostgreSQL and pgvector for hybrid search. It writes documents and their
indexing jobs together and computes the embeddings in the background.

**Where your data goes.** TK hosts the documents and computes embeddings locally.
A cloud agent can send the passages it receives to its model provider. Optional
integrations such as off-site backup, notifications, and credential-backed requests
also communicate with the destinations you configure.

## Documentation

| I want to… | Start here |
| --- | --- |
| See what an agent gets from TK | [Your first session](docs/FIRST-SESSION.md) |
| Install or update a bundle | [Installation](QUICKSTART.md) · [Agent-assisted installation](AGENT-INSTALL.md) |
| Connect a client and understand its access | [Connecting AI agents](docs/CONNECTING-AGENTS.md) |
| Explore the architecture and features | [Feature reference](FEATURES.md) · [Development](docs/DEVELOPMENT.md) |
| Operate and recover an instance | [Operations](docs/OPERATIONS.md) · [Restore](RESTORE.md) |

The web app includes a searchable handbook under **?** in English and German.
The interface also supports Spanish.

## Help shape TK

If you try TK, tell us what worked and where you got stuck. Help make the next
person's first session easier by reporting a problem, suggesting an improvement,
or fixing something in the docs. [See how to help](CONTRIBUTING.md).

## License

Copyright (C) 2026 Vitali Wottschel

The Knowledge is source-available under the [PolyForm Noncommercial License 1.0.0](LICENSE).
Personal and noncommercial use are covered by that license. Commercial use, including
internal use by a business, requires a separate license. Contact
[vitali.wottschel@outlook.com](mailto:vitali.wottschel@outlook.com) for commercial licensing.

See the [third-party notices](THIRD-PARTY-NOTICES.md) for bundled components.
