# Who sees what: departments and groups

Every document lives in at least one **department**. A department is an area, for
example "Analytics". **Groups** decide who sees it: a group is attached to
departments, and its members see their documents.

![Departments and groups](images/visibility.svg)

## Example

| Group | Members | attached to |
|---|---|---|
| Lab | Frank, Anna, Mehmet, Jonas, Lea | Analytics, Lab organisation, Shift handover |
| Production | Ole, Sven, Timo, Ralf | Production, Shift handover |
| Trial | Paul, Frank | Plant trial |

So the operators see their production and the shift handovers, but not the orders and
reagents of lab organisation. The trial results stay with Paul and Frank until they
have been discussed; then Frank also files the outcome under Analytics. Katrin, as
admin, sees everything.

## Special departments

- **public**: visible to everyone. Choose it on purpose only, never as a fallback.
- **Without department**: documents whose department was deleted. Admins file them
  again.

## Creating departments

Admins and supervisors create departments directly; user1 can propose one, which then
awaits approval. A document can live in several departments; it is then visible to
everyone who sees one of them.
