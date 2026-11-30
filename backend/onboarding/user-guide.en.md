# Welcome to The Knowledge

This text does not explain how the server is built; other documents do that.
It explains **what The Knowledge is for** and **how to work with it**, so that
it is useful from the first day.

## What this is for

The Knowledge is a place for knowledge that should be findable later:
decisions, findings, how-tos, research, events. It can serve a team, a single
project, or one person alone, for example someone who writes books or does
research.

AI assistants connected to this server read and write here just as people do.
A finding recorded today turns up again in three months, during a completely
different task, without having to be worked out again.

## What knowledge looks like here

Every entry is a document: one self-contained thing that makes sense on its own.
It can be a decision, an error with its solution, a how-to, a research note or
an event. A document has a clear title and is usually a paragraph to a page
long. Many such documents make up the collection.

## Knowledge connects

A document is never entirely alone here. When it is saved, what it is *about*
is recorded: which people, things, components, places or decisions appear in
it. Those things are related to one another. Next to the text, this creates a
second network, the relationship graph, without anyone drawing a connection by
hand.

**Example in a team.** In January a decision about the backup strategy is
entered, mentioning "Postgres" and "object storage". In March another person
enters an operations guide that also mentions "Postgres". Neither text refers to
the other. The question "What is connected to Postgres?" still shows both,
because both are about the same thing.

**Example when writing a book.** A character sketch mentions "Marta" and her
home town "Vilnius". Half a year later a research note on the history of Vilnius
is added, and a discarded scene in which Marta leaves home. None of these
documents names the others. The question "What belongs to Marta?" shows the
sketch and the scene, and "What do we have on Vilnius?" shows the research and
the sketch.

The more documents are added, the more such connections there are. A new entry
sits in a network made of everything that was there before.

## Who sees what: departments and groups

Every document is filed under one or more **departments**. A department is a
topic area or a project, for example "Purchasing", "Operations" or a book title.
A **group** is a set of people. Groups are attached to departments: members of a
group see the documents of the departments the group is attached to.

A new document always has to be filed under a department; nothing is filed
anywhere on its own. Until the first department exists, nothing can be added.
The department **Public** exists from the start and is seen by every signed-in
person; a document goes there only when it is meant for everyone. Whoever stores
something that is not meant for everyone, such as an unpublished text or a
confidential memo, files it under a department of its own, with only the right
group attached. Someone working alone needs a group with themselves as its only
member.

Creating a new department is up to a person with the role admin or supervisor.
Others create it as a draft that only they can see until an admin approves it.

## Examples of how to set it up

These are suggestions, not rules. The names are made up and can be changed.

**A team or a company.**
- Departments by area of work: "Operations", "Purchasing", "Customer projects".
- Documents: a decision with its reasons, an error case with cause and
  solution, a how-to, minutes of a meeting.
- Groups by responsibility: whoever works in "Operations" sees the department
  "Operations".

**A person who writes books.**
- One department per book, plus one for material that belongs to several.
- Documents: a character sketch, a plot decision with the reason ("why the
  timeline was rearranged"), a research note with its source, a discarded scene
  and why it was discarded.
- A group with the author alone, attached to the departments of the unpublished
  books. If an editor joins later, they are added to the group.

**Research or scientific work.**
- One department per research question.
- Documents: a source with its main claims and an assessment, an interim result,
  a rejected hypothesis with the reason.
- References to related documents, so that sources and results can be found
  again.

## How to work with it yourself

- **Search rather than browse.** Ask a question in plain language. No technical
  term or exact title is needed.
- **Go on from a find.** A document that was found comes with its neighbours in
  the relationship graph: whatever else concerns the same things, even if it was
  never linked directly.
- **Add something yourself** when a finding, an error or a decision might be
  needed again. What is not written down is lost the next time. What was
  discarded belongs there too, because it keeps someone from taking the same
  road again.

## Connecting an AI assistant

An assistant that understands MCP connects to the server with an access token
you create yourself: create a new token under "My tokens". It is shown only once.
The assistant is given the address and the token, and then reads the "Agent
Guide", the handbook that describes how it should work here. Like a password,
the token belongs only in the assistant's configuration, not in a document.

Before the assistant stores something, it says briefly what it is about to
store: the title, what it is about, which department. Nobody has to read the
whole text first; it is in the document afterwards and can be corrected at any
time, and every earlier version is kept. If you trust an assistant enough to let
it store without asking, switch that on for its token ("Agent may save without
asking"). It then tells you afterwards what it stored. Every change is in the
log, and where approval is required the document still waits for it. You can
switch it off at any time.

## What the assistant remembers

Besides the shared collection, every assistant has a small memory of its own per
project: notes such as "this is what we decided", "this is still open", "this is
where we stopped". Only the person the token belongs to sees these notes, not
even an admin. The assistant writes them without asking, and what has not been
needed for a month disappears by itself. What becomes important for others it
turns into a proper document when asked.

At the start of a session the assistant gets everything about a project in one
go: its notes, the recently changed documents and, if the project is
registered, its repository and ticket project.

## Access to other services: My secrets

If an assistant is to use other services, such as a ticket system or a package
registry, it needs their access keys. These do not belong in its configuration,
let alone in the chat. Instead you store them under "My secrets": with a name,
what it is for and which addresses it may be sent to. The value is stored
encrypted and never shown again.

The assistant never sees the key. It only names it and says what it wants to do
at the other service; The Knowledge inserts the key itself and sends the request,
but only to the allowed addresses. SSH keys work the same way: the assistant names
the machine and the command, The Knowledge logs in with the key and runs it. Every use is in the log. For this to work you
allow it once for the token ("Agent may use my secrets").

## Workflows, tickets and repositories

**Workflows every assistant knows.** A document whose title starts with
"Prompt:", such as "Prompt: Build a release", appears in the template menu of
every connected assistant. Places like {{version}} are asked for when it is used.
So a workflow is written down once and everyone follows it.

**Tickets.** A document can be linked to the tickets it belongs to. When a
ticket is done and its documents were not touched again afterwards, The
Knowledge reminds you to record the decision.

**Repositories.** Descriptions and decision records from the code repositories
can appear here automatically, with the repository's name in the title. They
are changed in the repository, not here; every change there follows by itself.

## Task lists: many small tasks in one go

Hand the assistant a pile of similar small tasks, say "go through these 30
tickets", and it puts them in a task list and works through it on its own instead
of asking about each one. When a task needs a decision, it parks it with its
question and goes on with the next. Under "Tasks" you see every list with its
progress, answer the collected questions at once, and the answered tasks go back
into the list. In the end the list is closed: its log becomes the final report,
kept with the list.

## Scanned pages and photos

Under "Scan import" you upload scanned PDFs or photos of book pages and worksheets,
say a chapter in three files, together with the source: for a book its title,
edition and the printed number of the first page, otherwise a title that says where
it comes from. The Knowledge reads the pages itself, marks uncertain spots and shows
picture and text side by side. You correct what is wrong, or let the assistant do it,
and it becomes a document that names book and page with every passage found.

## Why the effort pays off

A single document is a note. Many connected documents make a collection in
which relationships can be found that nobody wrote down individually. A
connected assistant then draws on the whole collection and follows the
connections between things, not only the hits of one text search.
