# Working memory and projects

## Working memory

Besides the shared knowledge, every assistant has small private notes per project:
"this is what we decided", "this is open", "this is where we stopped". It writes them
without asking. Only the person whose token it is sees them, no admin either. What
has not been needed for a month expires by itself.

When a note matters to others, the assistant turns it into a real document on
request, with the usual question first.

## Projects

A project bundles what belongs to one thing: name, description, repository, ticket
project and the departments of its documents. At the start of a session the assistant
fetches everything about the project in one call: the registration, its notes and the
recently changed documents.

*Example:* the project "Lean-air unit commissioning" bundles the Production and Plant
trial departments, the ticket project of plant maintenance and the assistants' notes.
Ole's assistant remembers which setting helped on the third start-up; Paul's, which
measurement series is still missing.
