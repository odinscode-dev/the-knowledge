package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Task lists: many small tasks an agent works through on its own. The agent
// creates a list (one instruction and one set of rules for all tasks), takes the next
// task, reports the outcome, and parks what needs the user instead of interrupting;
// the user answers all parked questions at once and the agent finishes the rest. The
// list keeps its own log; closing it turns log and states into the final report.

const (
	createTaskListToolName = "create_task_list"
	listTaskListsToolName  = "list_task_lists"
	taskListStatusToolName = "task_list_status"
	nextTaskToolName       = "next_task"
	finishTaskToolName     = "finish_task"
	noteTaskToolName       = "note_task"
	answerTaskToolName     = "answer_task"
	closeTaskListToolName  = "close_task_list"
)

// TaskNewItem is one task of a new list.
type TaskNewItem struct {
	Ref       string   `json:"ref"`
	Title     string   `json:"title"`
	Body      string   `json:"body"`
	DependsOn []int    `json:"depends_on,omitempty"`
	Criteria  []string `json:"criteria,omitempty"`
	Checks    []string `json:"checks,omitempty"`
}

// TaskCounts are a list's tasks by state.
type TaskCounts struct {
	Open       int `json:"open"`
	InProgress int `json:"in_progress"`
	Done       int `json:"done"`
	NeedsInput int `json:"needs_input"`
	Failed     int `json:"failed"`
	Total      int `json:"total"`
}

// TaskListSummary is a list without its tasks.
type TaskListSummary struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	Status    string     `json:"status"`
	Counts    TaskCounts `json:"counts"`
	CreatedAt time.Time  `json:"created_at"`
	ClosedAt  *time.Time `json:"closed_at,omitempty"`
}

// TaskItem is one task.
type TaskItem struct {
	ID            string   `json:"id"`
	ListID        string   `json:"list_id"`
	Position      int      `json:"position"`
	Ref           string   `json:"ref,omitempty"`
	Title         string   `json:"title"`
	Body          string   `json:"body,omitempty"`
	DependsOn     []int    `json:"depends_on,omitempty"`
	Criteria      []string `json:"criteria,omitempty"`
	Checks        []string `json:"checks,omitempty"`
	Status        string   `json:"status"`
	Note          string   `json:"note,omitempty"`
	Answer        string   `json:"answer,omitempty"`
	ClaimedBy     string   `json:"claimed_by,omitempty"`
	TicketSummary string   `json:"ticket_summary,omitempty"`
	TicketState   string   `json:"ticket_state,omitempty"`
}

// TaskLogEntry is one line of a list's log.
type TaskLogEntry struct {
	At    time.Time `json:"at"`
	Kind  string    `json:"kind"`
	Ref   string    `json:"ref,omitempty"`
	Entry string    `json:"entry"`
}

// TaskListDetail is a list with its tasks and latest log.
type TaskListDetail struct {
	TaskListSummary
	Instructions string         `json:"instructions"`
	Rules        string         `json:"rules"`
	Report       string         `json:"report,omitempty"`
	Items        []TaskItem     `json:"items"`
	Log          []TaskLogEntry `json:"log"`
}

// TaskNext is a task handed to the agent.
type TaskNext struct {
	TaskItem
	ListTitle         string `json:"list_title"`
	Instructions      string `json:"instructions"`
	Rules             string `json:"rules"`
	Remaining         int    `json:"remaining"`
	TicketDescription string `json:"ticket_description,omitempty"`
}

// TaskStore is the capability behind the task tools; errors are safe to show.
type TaskStore interface {
	Create(ctx context.Context, claimsJSON, title, instructions, rules string, items []TaskNewItem) (TaskListSummary, error)
	Lists(ctx context.Context, claimsJSON string, withClosed bool) ([]TaskListSummary, error)
	Get(ctx context.Context, claimsJSON, id string) (TaskListDetail, error)
	TakeNext(ctx context.Context, claimsJSON, listID, agent string) (TaskNext, bool, error)
	Add(ctx context.Context, claimsJSON, listID string, item TaskNewItem) (TaskItem, error)
	Remove(ctx context.Context, claimsJSON, itemID string) error
	ReorderOpen(ctx context.Context, claimsJSON, listID string, order []int) error
	Finish(ctx context.Context, claimsJSON, itemID, status, note, agent string, minutes int, workText string) (TaskItem, error)
	Note(ctx context.Context, claimsJSON, listID, itemID, entry string) error
	Answer(ctx context.Context, claimsJSON, itemID, answer string) (TaskItem, error)
	Close(ctx context.Context, claimsJSON, listID string) (string, error)
}

// SetTasks adds the task tools' backing store to the server.
func (s *Server) SetTasks(t TaskStore) { s.tasks = t }

func taskToolDefinitions() []any {
	str := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	listID := str("The task list's id (create_task_list, list_task_lists).")
	taskID := str("The task's id (next_task, task_list_status).")
	obj := func(props map[string]any, required ...string) map[string]any {
		return map[string]any{"type": "object", "properties": props, "required": required}
	}
	return []any{
		map[string]any{
			"name":  createTaskListToolName,
			"title": "Create a task list",
			"description": "Creates a list of many small tasks to work through one after another, e.g. 30 tickets fetched from YouTrack with call_with_secret. " +
				"instructions apply to every task (what to do with each, how to finish it — a prompt document from the library fits), rules say what you may do without asking (e.g. \"commit and push yes, deploy no, never delete\"). " +
				"Then loop: next_task, do it, finish_task — park anything that needs the user as needs_input and go on with the next instead of asking in between.",
			"inputSchema": obj(map[string]any{
				"title":        str("A short title, e.g. \"Minor tickets TK, November\"."),
				"instructions": str("What to do with each task, for all of them."),
				"rules":        str("What you may do without asking, and what never."),
				"tasks": map[string]any{
					"type": "array", "minItems": 1, "maxItems": 500,
					"items": obj(map[string]any{
						"ref":        str("Optional. An outside id, e.g. the ticket TK-17."),
						"title":      str("What the task is, in a line."),
						"body":       str("Optional. Details, e.g. the ticket's description."),
						"depends_on": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "Optional task positions that must be done first."},
						"criteria":   map[string]any{"type": "array", "items": str("A completion criterion.")},
						"checks":     map[string]any{"type": "array", "items": str("A verification step.")},
					}, "title"),
				},
			}, "title", "tasks"),
		},
		map[string]any{
			"name": "add_task", "title": "Add a task", "description": "Adds an open task to an existing task list.",
			"inputSchema": obj(map[string]any{"list_id": listID, "task": obj(map[string]any{"ref": str("Optional ticket or external id."), "title": str("Task title."), "body": str("Task details."), "depends_on": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}}, "criteria": map[string]any{"type": "array", "items": str("Completion criterion.")}, "checks": map[string]any{"type": "array", "items": str("Verification step.")}}, "title")}, "list_id", "task"),
		},
		map[string]any{
			"name": "remove_task", "title": "Remove a task", "description": "Removes only an unstarted open task.",
			"inputSchema": obj(map[string]any{"task_id": taskID}, "task_id"),
		},
		map[string]any{
			"name": "reorder_tasks", "title": "Reorder open tasks", "description": "Reorders open tasks by their current positions; started and finished tasks are protected.",
			"inputSchema": obj(map[string]any{"list_id": listID, "order": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}}}, "list_id", "order"),
		},
		map[string]any{
			"name":        listTaskListsToolName,
			"title":       "List task lists",
			"description": "Lists your task lists with their progress (open first). Use it at the start of a session to pick up a list you were working on.",
			"inputSchema": obj(map[string]any{"include_closed": map[string]any{"type": "boolean", "description": "Optional. Also closed lists."}}),
		},
		map[string]any{
			"name":        taskListStatusToolName,
			"title":       "Task list status",
			"description": "A list's progress, every task with its state, the questions waiting for the user, and the latest log. Collect the waiting questions from here to ask the user all at once.",
			"inputSchema": obj(map[string]any{"list_id": listID}, "list_id"),
		},
		map[string]any{
			"name":  nextTaskToolName,
			"title": "Take the next task",
			"description": "Reserves the next open task of a list for you (for two hours; another agent will not take it) and returns it with the list's instructions and rules. " +
				"A ticket ref is checked against live YouTrack before work begins; unavailable or already closed tickets are parked. A task the user answered comes back with the answer. When nothing is left to take, it says what waits for the user and what failed.",
			"inputSchema": obj(map[string]any{
				"list_id": listID,
				"agent":   str("Optional. Your name for the log, e.g. \"Claude in TK repo\"."),
			}, "list_id"),
		},
		map[string]any{
			"name":  finishTaskToolName,
			"title": "Report a task's outcome",
			"description": "Records what came of a task: done (note optional: what you did), needs_input (the task is parked; note is the question for the user, specific enough to answer without context), or failed (note: why). For ticket refs, done verifies that YouTrack has not changed, books measured time, sets Done and verifies both. Supply duration_minutes and work_text for ticket tasks. " +
				"Then take the next task — do not stop for a parked one.",
			"inputSchema": obj(map[string]any{
				"task_id":          taskID,
				"status":           map[string]any{"type": "string", "enum": []string{"done", "needs_input", "failed"}},
				"note":             str("What you did, the question for the user, or why it failed."),
				"agent":            str("Optional. The name you gave next_task. With it, a task whose reservation ran out and that another agent took since is not overwritten."),
				"duration_minutes": map[string]any{"type": "integer", "description": "For ticket tasks marked done: actual worked time, rounded to five minutes, at least five. Never estimate or invent it."},
				"work_text":        str("For ticket tasks marked done: concise description of the completed work."),
			}, "task_id", "status"),
		},
		map[string]any{
			"name":        noteTaskToolName,
			"title":       "Write to a task list's log",
			"description": "Adds a line to the list's log, about one task or the whole list: decisions, findings, what a later session should know. The log does not expire and becomes part of the final report.",
			"inputSchema": obj(map[string]any{"list_id": listID, "task_id": str("Optional. The task the note is about."), "text": str("The note.")}, "list_id", "text"),
		},
		map[string]any{
			"name":        answerTaskToolName,
			"title":       "Answer a parked task",
			"description": "Gives a task that waits for the user (or failed) the user's answer and puts it back into the list; next_task hands it out again with the answer. Use it when the user answers in the chat; in the web interface they answer under \"Tasks\".",
			"inputSchema": obj(map[string]any{"task_id": taskID, "answer": str("The user's answer, in their words.")}, "task_id", "answer"),
		},
		map[string]any{
			"name":        closeTaskListToolName,
			"title":       "Close a task list",
			"description": "Closes a list and stores its final report (what is done, what waits for the user and why, what failed, the full log). Returns the report; show the user a summary. Open tasks may remain; the report names them.",
			"inputSchema": obj(map[string]any{"list_id": listID}, "list_id"),
		},
	}
}

func (s *Server) callTasks(ctx context.Context, claimsJSON, name string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.tasks == nil {
		return toolError("task lists are not available on this server"), nil
	}
	var a struct {
		Title           string        `json:"title"`
		Instructions    string        `json:"instructions"`
		Rules           string        `json:"rules"`
		Tasks           []TaskNewItem `json:"tasks"`
		Task            TaskNewItem   `json:"task"`
		Order           []int         `json:"order"`
		IncludeClosed   bool          `json:"include_closed"`
		ListID          string        `json:"list_id"`
		TaskID          string        `json:"task_id"`
		Agent           string        `json:"agent"`
		Status          string        `json:"status"`
		Note            string        `json:"note"`
		Text            string        `json:"text"`
		Answer          string        `json:"answer"`
		DurationMinutes int           `json:"duration_minutes"`
		WorkText        string        `json:"work_text"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return argsError(err)
		}
	}
	fail := func(err error) (map[string]any, *rpcError) { return toolError(err.Error()), nil }
	switch name {
	case createTaskListToolName:
		sm, err := s.tasks.Create(ctx, claimsJSON, a.Title, a.Instructions, a.Rules, a.Tasks)
		if err != nil {
			return fail(err)
		}
		return textResult(fmt.Sprintf("Task list %q created (list_id=%s, %d task(s)). Now work through it: next_task, do the task, finish_task — park what needs the user as needs_input and go on.", sm.Title, sm.ID, sm.Counts.Total),
			map[string]any{"list": sm}), nil
	case "add_task":
		it, err := s.tasks.Add(ctx, claimsJSON, a.ListID, a.Task)
		if err != nil {
			return fail(err)
		}
		return textResult("Added task "+label(it)+".", map[string]any{"task": it}), nil
	case "remove_task":
		if err := s.tasks.Remove(ctx, claimsJSON, a.TaskID); err != nil {
			return fail(err)
		}
		return textResult("Removed the open task.", map[string]any{"removed": true}), nil
	case "reorder_tasks":
		if err := s.tasks.ReorderOpen(ctx, claimsJSON, a.ListID, a.Order); err != nil {
			return fail(err)
		}
		return textResult("Reordered open tasks.", map[string]any{"reordered": true}), nil
	case listTaskListsToolName:
		lists, err := s.tasks.Lists(ctx, claimsJSON, a.IncludeClosed)
		if err != nil {
			return fail(err)
		}
		if len(lists) == 0 {
			return textResult("No task lists.", map[string]any{"lists": lists}), nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%d task list(s):", len(lists))
		for _, l := range lists {
			fmt.Fprintf(&b, "\n- %q (list_id=%s, %s): %s", l.Title, l.ID, l.Status, countsLine(l.Counts))
		}
		return textResult(b.String(), map[string]any{"lists": lists}), nil
	case taskListStatusToolName:
		d, err := s.tasks.Get(ctx, claimsJSON, a.ListID)
		if err != nil {
			return fail(err)
		}
		return textResult(statusText(d), map[string]any{"list": d}), nil
	case nextTaskToolName:
		n, ok, err := s.tasks.TakeNext(ctx, claimsJSON, a.ListID, a.Agent)
		if err != nil {
			return fail(err)
		}
		if !ok {
			d, err := s.tasks.Get(ctx, claimsJSON, a.ListID)
			if err != nil {
				return fail(err)
			}
			text := "Nothing left to take. " + countsLine(d.Counts) + "."
			if q := waiting(d); q != "" {
				text += "\nWaiting for the user — ask all of these at once, then answer_task each:" + q
			}
			if d.Counts.InProgress > 0 {
				text += fmt.Sprintf("\n%d task(s) are still taken by an agent (reserved for two hours).", d.Counts.InProgress)
			}
			text += "\nWhen everything is settled: close_task_list for the final report."
			return textResult(text, map[string]any{"list": d.TaskListSummary, "next": nil}), nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Task %d of list %q (task_id=%s, %d more open):\n%s", n.Position, n.ListTitle, n.ID, n.Remaining, label(n.TaskItem))
		if n.Body != "" {
			b.WriteString("\n\n" + n.Body)
		}
		if n.TicketSummary != "" {
			fmt.Fprintf(&b, "\n\nLive ticket: %s (%s)", n.TicketSummary, n.TicketState)
			if n.TicketDescription != "" {
				b.WriteString("\n" + n.TicketDescription)
			}
		}
		if len(n.DependsOn) > 0 {
			fmt.Fprintf(&b, "\n\nDepends on task positions: %v", n.DependsOn)
		}
		if len(n.Criteria) > 0 {
			b.WriteString("\n\nCompletion criteria:\n- " + strings.Join(n.Criteria, "\n- "))
		}
		if len(n.Checks) > 0 {
			b.WriteString("\n\nVerification steps:\n- " + strings.Join(n.Checks, "\n- "))
		}
		if n.Answer != "" {
			fmt.Fprintf(&b, "\n\nThe user answered your earlier question (%s): %s", n.Note, n.Answer)
		}
		if n.Instructions != "" {
			b.WriteString("\n\nInstructions for every task:\n" + n.Instructions)
		}
		if n.Rules != "" {
			b.WriteString("\n\nRules:\n" + n.Rules)
		}
		b.WriteString("\n\nWhen done: finish_task (done, needs_input with the question, or failed with the reason), then next_task.")
		return textResult(b.String(), map[string]any{"task": n}), nil
	case finishTaskToolName:
		it, err := s.tasks.Finish(ctx, claimsJSON, a.TaskID, a.Status, a.Note, a.Agent, a.DurationMinutes, a.WorkText)
		if err != nil {
			return fail(err)
		}
		return textResult(fmt.Sprintf("Recorded: %s is %s. Take the next task with next_task.", label(it), it.Status), map[string]any{"task": it}), nil
	case noteTaskToolName:
		if err := s.tasks.Note(ctx, claimsJSON, a.ListID, a.TaskID, a.Text); err != nil {
			return fail(err)
		}
		return textResult("Noted in the list's log.", map[string]any{"noted": true}), nil
	case answerTaskToolName:
		it, err := s.tasks.Answer(ctx, claimsJSON, a.TaskID, a.Answer)
		if err != nil {
			return fail(err)
		}
		return textResult(fmt.Sprintf("%s is back in the list with the answer; next_task hands it out.", label(it)), map[string]any{"task": it}), nil
	case closeTaskListToolName:
		report, err := s.tasks.Close(ctx, claimsJSON, a.ListID)
		if err != nil {
			return fail(err)
		}
		return textResult("List closed. Final report (also kept with the list; store it as a document with add_knowledge if the user wants it in the knowledge base):\n\n"+report, map[string]any{"report": report}), nil
	}
	return toolError("unknown tool: " + name), nil
}

func label(it TaskItem) string {
	if it.Ref != "" {
		return it.Ref + " " + it.Title
	}
	return it.Title
}

func countsLine(c TaskCounts) string {
	return fmt.Sprintf("%d of %d done, %d open, %d in progress, %d waiting for the user, %d failed", c.Done, c.Total, c.Open, c.InProgress, c.NeedsInput, c.Failed)
}

func waiting(d TaskListDetail) string {
	var b strings.Builder
	for _, it := range d.Items {
		if it.Status == "needs_input" || it.Status == "failed" {
			fmt.Fprintf(&b, "\n- %s (task_id=%s, %s): %s", label(it), it.ID, it.Status, it.Note)
		}
	}
	return b.String()
}

func statusText(d TaskListDetail) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%q (list_id=%s, %s): %s.", d.Title, d.ID, d.Status, countsLine(d.Counts))
	if q := waiting(d); q != "" {
		b.WriteString("\n\nWaiting for the user / failed:" + q)
	}
	b.WriteString("\n\nTasks:")
	for _, it := range d.Items {
		fmt.Fprintf(&b, "\n%3d. [%s] %s", it.Position, it.Status, label(it))
	}
	if len(d.Log) > 0 {
		b.WriteString("\n\nLatest log:")
		for i, e := range d.Log {
			if i == 15 {
				break
			}
			ref := ""
			if e.Ref != "" {
				ref = " [" + e.Ref + "]"
			}
			fmt.Fprintf(&b, "\n- %s %s%s: %s", e.At.Format("01-02 15:04"), e.Kind, ref, e.Entry)
		}
	}
	if d.Report != "" {
		b.WriteString("\n\nThe list is closed; its report is in structuredContent.list.report.")
	}
	return b.String()
}
