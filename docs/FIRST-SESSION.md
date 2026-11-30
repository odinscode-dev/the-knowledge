# Your first session with The Knowledge

Try TK with one fictional project decision. You'll see how a new agent session
can find the original reason and how private project notes carry work forward.

## 1. Give your agent something to find

Sign in to TK and choose a department you're allowed to use for this example.
On a fresh instance, create a department such as **Demo** and give the test
account access if it needs it. Open the web app's **?** handbook for the
department and group setup.

If you already have a [connected agent](CONNECTING-AGENTS.md), give it this
prompt. Replace **Demo** if you chose a different department.

> Read TK's Agent Guide. Prepare a document called **Atlas rollout: why we
> paused** in the **Demo** department, using the example text below. Show me the
> proposed document before saving it.
>
> We postponed the Atlas rollout because the restore drill had not finished.
> The new rollout date will be set after Operations verifies the restored
> database and records the result. The decision was about recovery readiness.

Once you've reviewed the proposal, confirm the save. If your account's documents
require approval, ask an admin or supervisor to approve the example before
trying it with another account.

**Just exploring in the browser?** Search for **Agent Guide** in a fresh
installation. Select a matching passage to read it in its document. Continue
with the Atlas example when you have a connected agent.

## 2. Ask from a new session

Open a new session in the connected client. Give it just this question:

> Why did we postpone the Atlas rollout? Look it up in The Knowledge and name
> the source document and the passage that supports your answer.

Look for both parts of the answer. **The restore drill had not finished**, and
**Operations had to verify the restored database and record the result before rescheduling**.
Open the source in TK to see what the agent used. You can also search for
`Atlas rollout` in the web app.

To see the access boundary, repeat the query from a different account that has no
access to **Demo**. Use an ordinary account rather than an admin or supervisor,
since those roles can see across departments. The Atlas document should be absent
from its results.

## 3. Hand off work to a later session

Ask your original agent to keep a private note:

> In TK, remember under project **ATLAS** that the next step is to review the
> restore drill result with Operations. Keep this as a private working note.

In a later session, ask the agent to run `project_brief` for **ATLAS**. The note
should appear for the same account. The note is personal context. The saved Atlas
decision stays in **Demo**, where other authorized accounts can find it.

[Connect an agent](CONNECTING-AGENTS.md) · [Explore the features](../FEATURES.md) ·
[Back to the overview](../README.md)
