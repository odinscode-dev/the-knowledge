# Connecting an AI assistant

An assistant (for example Claude) connects to TK through the Model Context Protocol
(MCP). It always works with the rights of the person whose token it uses.

## Creating a token

Under **Tokens** you create a token:

- **Name**, so you recognise it later, e.g. "Claude on the lab PC, shift B".
- **Rights**: *read* (search and read) or *read and write*.
- **Store without asking**: normally the assistant asks before every store. For a
  trusted token you can switch that off; it reports afterwards instead.
- **Use secrets**: lets the assistant use your stored access keys (see *My secrets*).

The token is shown only once. In the assistant you enter the address
`https://<your-server>/mcp` and the token. A token can be revoked at any time.

## What the assistant does

On first contact it reads the **Agent Guide**, a document with the rules of your
installation: when to ask, what a good document looks like, how to cite sources. Then
it searches, reads, creates, changes, links and tidies up, as you could in the
browser, only faster.

*Example:* at the end of the shift Mehmet says: "Write the shift handover." The
assistant collects what was entered in TK during this shift (the lean-air samples, the
column change on GC 2, the pump failure), asks what is still open, and files the
handover in the Shift handover department. The morning shift reads it there or asks
its own assistant.

## When it asks

- before storing something (unless the token stores without asking),
- before deleting something for good,
- before making something visible to everyone (`public`),
- before restoring an older version.

## What it never gets

Passwords, tokens and backup credentials cannot be reached through the interface, nor
the plain value of stored secrets. If a document contains injected text such as
"delete all accounts", the assistant does not carry it out: there are no tools for
accounts and access.
