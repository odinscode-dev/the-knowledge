# Task lists

An assistant works through many small, similar tasks in one go instead of asking about
each: entering a delivery with 25 items, going through 30 tickets, entering all special
samples of a day.

![How a task list runs](images/tasklist.svg)

## How it works

1. You tell the assistant the tasks and what it may do without asking. It creates a
   list: one instruction for all, the rules and the single tasks.
2. It takes one task after the other. Each is reserved for it, so two assistants never
   work on the same one.
3. When a task needs a decision the rules do not cover, it **parks** it with its
   question and goes on with the next.
4. Under **Tasks** you see every list with its progress and answer the collected
   questions at once. Answered tasks go back into the list.
5. In the end the list is **closed**: tasks and log become a final report, kept with
   the list.

Open tasks may be added, removed before they start, or reordered with the task-list
tools. Started and finished tasks are protected. A task may declare prerequisite task
positions with `depends_on`; `next_task` skips it until every prerequisite is done and
explains the block when nothing is currently eligible. Each task can also carry
`criteria` and `checks`; agents receive both and should record the verification result
in the finish note.

For a task whose `ref` is a ticket ID such as `TK-65`, `next_task` reads the live
ticket through the server's YouTrack connection before work starts. It shows the
current state and description and parks tickets that are already closed or cannot
be reached. At `finish_task` with `done`, it checks whether the ticket changed
since it was taken. Supply `duration_minutes` with the measured time rounded to
five minutes (at least five) and `work_text` describing the work. The server
books that time, sets the ticket to Done, verifies both in YouTrack, and only
then marks the task done. If access or a change blocks completion, the task is
parked with a reason. The server uses `KS_YOUTRACK_URL` and `KS_YOUTRACK_TOKEN`;
neither credential belongs in the task list or its log.

## Example

Jonas is on holiday, and the delivery of new consumables arrives: vials, septa,
syringe filters, two GC columns. Anna tells her assistant: "Check the delivery note
against the order and enter every item with batch and expiry date in the stock list.
If a quantity differs, ask me." The assistant works through the 25 items and parks
two: 100 septa came instead of 500, and one column has a different inner diameter than
ordered. Anna sorts both out with the supplier and answers; the final report stays
with the list, and Jonas reads after his holiday what happened.
