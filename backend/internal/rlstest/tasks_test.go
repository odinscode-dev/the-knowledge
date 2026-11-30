package rlstest

import (
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/tasks"
)

// a task list belongs to the account that created it. Agents take tasks one at
// a time (never the same one twice), park the ones that need the user, the user answers,
// and closing the list stores the report. Others may not change it; staff may read it.

func newTaskList(t *testing.T, svc *tasks.Service, owner string, n int) tasks.Summary {
	t.Helper()
	items := make([]tasks.NewItem, n)
	for i := range items {
		items[i] = tasks.NewItem{Ref: "T-" + string(rune('A'+i)), Title: "Task " + string(rune('A'+i))}
	}
	l, err := svc.Create(ctx(), claims(owner), tasks.NewList{Title: "Bulk " + randSuffix(), Instructions: "Do it.", Rules: "Ask before deleting.", Items: items})
	if err != nil {
		t.Fatalf("create list: %v", err)
	}
	return l
}

func TestTasks_WorkThroughParkAnswerAndClose(t *testing.T) {
	requireDB(t)
	svc := tasks.New(testDB)
	owner := newUser(t, "user2")
	c := claims(owner)
	l := newTaskList(t, svc, owner, 3)
	if l.Counts.Total != 3 || l.Counts.Open != 3 {
		t.Fatalf("counts after create: %+v", l.Counts)
	}

	// Two agents take tasks: they get different ones, in order.
	a, ok, err := svc.TakeNext(ctx(), c, l.ID, "agent-1")
	if err != nil || !ok || a.Ref != "T-A" || a.Instructions != "Do it." || a.Rules != "Ask before deleting." {
		t.Fatalf("first take: %+v %v %v", a, ok, err)
	}
	b, ok, err := svc.TakeNext(ctx(), c, l.ID, "agent-2")
	if err != nil || !ok || b.Ref != "T-B" || b.Remaining != 1 {
		t.Fatalf("second take: %+v %v %v", b, ok, err)
	}

	if _, err := svc.Finish(ctx(), c, a.ID, tasks.StatusDone, "fixed", ""); err != nil {
		t.Fatalf("finish done: %v", err)
	}
	if _, err := svc.Finish(ctx(), c, a.ID, tasks.StatusFailed, "late", ""); !errors.Is(err, tasks.ErrInvalid) {
		t.Fatalf("finishing a task that is already done: err = %v, want ErrInvalid", err)
	}
	if _, err := svc.Finish(ctx(), c, b.ID, tasks.StatusNeedsInput, "", ""); !errors.Is(err, tasks.ErrInvalid) {
		t.Fatalf("parking without a question must fail: %v", err)
	}
	if _, err := svc.Finish(ctx(), c, b.ID, tasks.StatusNeedsInput, "Delete the old page?", ""); err != nil {
		t.Fatalf("park: %v", err)
	}
	if err := svc.Note(ctx(), c, l.ID, b.ID, "looked at the history"); err != nil {
		t.Fatalf("note: %v", err)
	}

	// The work goes on with the next task while T-B waits.
	n, ok, err := svc.TakeNext(ctx(), c, l.ID, "agent-1")
	if err != nil || !ok || n.Ref != "T-C" {
		t.Fatalf("take after parking: %+v %v %v", n, ok, err)
	}
	if _, err := svc.Finish(ctx(), c, n.ID, tasks.StatusFailed, "no access", ""); err != nil {
		t.Fatalf("fail: %v", err)
	}
	if _, ok, err := svc.TakeNext(ctx(), c, l.ID, "agent-1"); err != nil || ok {
		t.Fatalf("nothing should be left: %v %v", ok, err)
	}

	// The user answers; the task is open again and carries the answer.
	if _, err := svc.Answer(ctx(), c, a.ID, "x"); err == nil {
		t.Fatal("a done task must not take an answer")
	}
	if _, err := svc.Answer(ctx(), c, b.ID, "Yes, delete it."); err != nil {
		t.Fatalf("answer: %v", err)
	}
	again, ok, err := svc.TakeNext(ctx(), c, l.ID, "agent-1")
	if err != nil || !ok || again.ID != b.ID || again.Answer != "Yes, delete it." || again.Note != "Delete the old page?" {
		t.Fatalf("answered task back in the list: %+v %v %v", again, ok, err)
	}
	if _, err := svc.Finish(ctx(), c, again.ID, tasks.StatusDone, "deleted", ""); err != nil {
		t.Fatalf("finish answered: %v", err)
	}

	report, err := svc.Close(ctx(), c, l.ID)
	if err != nil {
		t.Fatalf("close: %v", err)
	}
	for _, want := range []string{"## Done (2)", "- T-B Task B: deleted (answer: Yes, delete it.)", "## Failed (1)", "looked at the history"} {
		if !strings.Contains(report, want) {
			t.Errorf("report misses %q:\n%s", want, report)
		}
	}
	d, err := svc.Get(ctx(), c, l.ID)
	if err != nil || d.Status != "closed" || d.Report != report || d.ClosedAt == nil {
		t.Fatalf("closed list: %+v %v", d.Summary, err)
	}
	if _, _, err := svc.TakeNext(ctx(), c, l.ID, "agent-1"); !errors.Is(err, tasks.ErrClosed) {
		t.Errorf("a closed list hands out tasks: %v", err)
	}
	if got, err := svc.Lists(ctx(), c, false); err != nil || len(got) != 0 {
		t.Errorf("closed list shown without asking: %v %v", got, err)
	}
	if got, err := svc.Lists(ctx(), c, true); err != nil || len(got) != 1 {
		t.Errorf("closed list missing when asked: %v %v", got, err)
	}
}

func TestTasks_ExpiredLeaseIsTakenAgain(t *testing.T) {
	requireDB(t)
	svc := tasks.New(testDB)
	owner := newUser(t, "user2")
	l := newTaskList(t, svc, owner, 1)
	first, ok, err := svc.TakeNext(ctx(), claims(owner), l.ID, "agent-1")
	if err != nil || !ok {
		t.Fatalf("take: %v %v", ok, err)
	}
	if _, ok, _ := svc.TakeNext(ctx(), claims(owner), l.ID, "agent-2"); ok {
		t.Fatal("a reserved task was handed out twice")
	}
	if _, err := adminDB.Pool().Exec(ctx(), `update public.task_items set lease_until = now() - interval '1 minute' where id = $1::uuid`, first.ID); err != nil {
		t.Fatal(err)
	}
	again, ok, err := svc.TakeNext(ctx(), claims(owner), l.ID, "agent-2")
	if err != nil || !ok || again.ID != first.ID || again.ClaimedBy != "agent-2" {
		t.Fatalf("expired reservation not taken again: %+v %v %v", again, ok, err)
	}
	if _, err := svc.Finish(ctx(), claims(owner), first.ID, tasks.StatusFailed, "late", "agent-1"); !errors.Is(err, tasks.ErrInvalid) {
		t.Fatalf("the first agent finishing a task the second has taken since: err = %v, want ErrInvalid", err)
	}
	if _, err := svc.Finish(ctx(), claims(owner), first.ID, tasks.StatusDone, "done", "agent-2"); err != nil {
		t.Fatalf("the agent holding the task finishes it: %v", err)
	}
}

func TestTasks_TicketSnapshotRespectsReservation(t *testing.T) {
	requireDB(t)
	svc := tasks.New(testDB)
	owner := newUser(t, "user2")
	l := newTaskList(t, svc, owner, 1)
	item, ok, err := svc.TakeNext(ctx(), claims(owner), l.ID, "agent-1")
	if err != nil || !ok {
		t.Fatalf("take: %v %v", ok, err)
	}
	if err := svc.SetTicketSnapshot(ctx(), claims(owner), item.ID, "agent-2", 123, "Summary", "Open"); !errors.Is(err, tasks.ErrNotFound) {
		t.Fatalf("another agent updated snapshot: %v", err)
	}
	if err := svc.SetTicketSnapshot(ctx(), claims(owner), item.ID, "agent-1", 123, "Summary", "Open"); err != nil {
		t.Fatal(err)
	}
	got, err := svc.TicketClaim(ctx(), claims(owner), item.ID, "agent-1")
	if err != nil || got.TicketUpdatedMS == nil || *got.TicketUpdatedMS != 123 || got.TicketSummary != "Summary" || got.TicketState != "Open" {
		t.Fatalf("snapshot: %+v, %v", got, err)
	}
	other := newUser(t, "user1")
	if _, err := svc.TicketClaim(ctx(), claims(other), item.ID, "agent-1"); !errors.Is(err, tasks.ErrNotFound) {
		t.Fatalf("other user read ticket snapshot: %v", err)
	}
}

func TestTasks_OnlyTheOwnerChangesStaffMayRead(t *testing.T) {
	requireDB(t)
	svc := tasks.New(testDB)
	owner := newUser(t, "user2")
	l := newTaskList(t, svc, owner, 2)
	item, _, err := svc.TakeNext(ctx(), claims(owner), l.ID, "agent")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Finish(ctx(), claims(owner), item.ID, tasks.StatusNeedsInput, "question", ""); err != nil {
		t.Fatal(err)
	}

	for _, role := range []string{"user1", "user2", "supervisor", "admin"} {
		other := newUser(t, role)
		c := claims(other)
		staff := role == "supervisor" || role == "admin"

		_, err := svc.Get(ctx(), c, l.ID)
		if staff && err != nil {
			t.Errorf("%s cannot read the list: %v", role, err)
		}
		if !staff && !errors.Is(err, tasks.ErrNotFound) {
			t.Errorf("%s reads someone else's list: %v", role, err)
		}
		if got, err := svc.Lists(ctx(), c, true); err != nil || len(got) != 0 {
			t.Errorf("%s gets someone else's list in their own overview: %v %v", role, got, err)
		}
		if _, _, err := svc.TakeNext(ctx(), c, l.ID, "intruder"); !errors.Is(err, tasks.ErrNotFound) {
			t.Errorf("%s takes a task of someone else's list: %v", role, err)
		}
		if _, err := svc.Finish(ctx(), c, item.ID, tasks.StatusDone, "", ""); !errors.Is(err, tasks.ErrNotFound) {
			t.Errorf("%s finishes someone else's task: %v", role, err)
		}
		if _, err := svc.Answer(ctx(), c, item.ID, "sure"); err == nil {
			t.Errorf("%s answers someone else's task", role)
		}
		if err := svc.Note(ctx(), c, l.ID, "", "hi"); !errors.Is(err, tasks.ErrNotFound) {
			t.Errorf("%s writes into someone else's log: %v", role, err)
		}
		if _, err := svc.Close(ctx(), c, l.ID); err == nil {
			t.Errorf("%s closes someone else's list", role)
		}

		// Straight SQL, past the service.
		var changed int64
		err = testDB.WithUser(ctx(), c, func(tx pgx.Tx) error {
			for _, q := range []string{
				`update public.task_items set status = 'done' where list_id = $1::uuid`,
				`delete from public.task_items where list_id = $1::uuid`,
				`update public.task_lists set status = 'closed' where id = $1::uuid`,
				`delete from public.task_lists where id = $1::uuid`,
			} {
				tag, err := tx.Exec(ctx(), q, l.ID)
				if err != nil {
					return err
				}
				changed += tag.RowsAffected()
			}
			return nil
		})
		if err != nil || changed != 0 {
			t.Errorf("%s changed %d rows of someone else's list directly: %v", role, changed, err)
		}
	}

	d, err := svc.Get(ctx(), claims(owner), l.ID)
	if err != nil || d.Status != "open" || d.Counts.NeedsInput != 1 || d.Counts.Open != 1 {
		t.Fatalf("list changed by others: %+v %v", d.Summary, err)
	}
}
