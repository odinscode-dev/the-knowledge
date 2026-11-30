package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/odinscode-dev/the-knowledge/internal/mcp"
	"github.com/odinscode-dev/the-knowledge/internal/tasks"
	"github.com/odinscode-dev/the-knowledge/internal/tickets"
)

// Task lists: the web interface shows progress, answers parked tasks and closes
// lists; agents use the MCP tools. Rights come from migration 0064.

func taskListsHandler(svc *tasks.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		lists, err := svc.Lists(r.Context(), p.ClaimsJSON, r.URL.Query().Get("closed") == "1")
		if err != nil {
			writeTaskError(w, logger, "list", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"lists": lists})
	}
}

func taskListHandler(svc *tasks.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		d, err := svc.Get(r.Context(), p.ClaimsJSON, r.PathValue("id"))
		if err != nil {
			writeTaskError(w, logger, "read", err)
			return
		}
		writeJSON(w, http.StatusOK, d)
	}
}

func taskListCloseHandler(svc *tasks.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		report, err := svc.Close(r.Context(), p.ClaimsJSON, r.PathValue("id"))
		if err != nil {
			writeTaskError(w, logger, "close", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"report": report})
	}
}

func taskAnswerHandler(svc *tasks.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		var body struct {
			Answer string `json:"answer"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, errInvalidJSON)
			return
		}
		it, err := svc.Answer(r.Context(), p.ClaimsJSON, r.PathValue("id"), body.Answer)
		if err != nil {
			writeTaskError(w, logger, "answer", err)
			return
		}
		writeJSON(w, http.StatusOK, it)
	}
}

func writeTaskError(w http.ResponseWriter, logger *slog.Logger, op string, err error) {
	switch {
	case errors.Is(err, tasks.ErrNotFound):
		writeError(w, http.StatusNotFound, errTaskNotFound)
	case errors.Is(err, tasks.ErrInvalid), errors.Is(err, tasks.ErrClosed), strings.Contains(err.Error(), "waiting for an answer"):
		writeError(w, http.StatusBadRequest, errTaskInvalid, errParams{"reason": err.Error()})
	default:
		logger.Error("task list "+op+" failed", "err", err)
		writeError(w, http.StatusInternalServerError, errInternal)
	}
}

// mcpTasksAdapter implements mcp.TaskStore on internal/tasks. The two packages share
// field names and JSON shapes, so values are converted through JSON.
type mcpTasksAdapter struct {
	svc     *tasks.Service
	tickets *tickets.Service
	logger  *slog.Logger
}

func convert[T any](in any) T {
	var out T
	raw, _ := json.Marshal(in)
	_ = json.Unmarshal(raw, &out)
	return out
}

func (a mcpTasksAdapter) safe(op string, err error) error {
	if err == nil || errors.Is(err, tasks.ErrNotFound) || errors.Is(err, tasks.ErrInvalid) || errors.Is(err, tasks.ErrClosed) || strings.Contains(err.Error(), "waiting for an answer") {
		return err
	}
	a.logger.Error("task list "+op+" failed", "err", err)
	return errors.New("internal error in the task lists")
}

func (a mcpTasksAdapter) Create(ctx context.Context, claimsJSON, title, instructions, rules string, items []mcp.TaskNewItem) (mcp.TaskListSummary, error) {
	sm, err := a.svc.Create(ctx, claimsJSON, tasks.NewList{Title: title, Instructions: instructions, Rules: rules, Items: convert[[]tasks.NewItem](items)})
	return convert[mcp.TaskListSummary](sm), a.safe("create", err)
}

func (a mcpTasksAdapter) Lists(ctx context.Context, claimsJSON string, withClosed bool) ([]mcp.TaskListSummary, error) {
	l, err := a.svc.Lists(ctx, claimsJSON, withClosed)
	return convert[[]mcp.TaskListSummary](l), a.safe("list", err)
}

func (a mcpTasksAdapter) Get(ctx context.Context, claimsJSON, id string) (mcp.TaskListDetail, error) {
	d, err := a.svc.Get(ctx, claimsJSON, id)
	return convert[mcp.TaskListDetail](d), a.safe("read", err)
}

func (a mcpTasksAdapter) TakeNext(ctx context.Context, claimsJSON, listID, agent string) (mcp.TaskNext, bool, error) {
	for i := 0; i <= tasks.MaxItems; i++ {
		n, ok, err := a.svc.TakeNext(ctx, claimsJSON, listID, agent)
		if err != nil || !ok {
			return convert[mcp.TaskNext](n), ok, a.safe("next", err)
		}
		if _, err := tickets.Normalize(n.Ref); err != nil {
			return convert[mcp.TaskNext](n), true, nil
		}
		var ticket tickets.TaskTicket
		if a.tickets == nil {
			err = errors.New("server-wide YouTrack connection is unavailable")
		} else {
			ticket, err = a.tickets.ReadTaskTicket(ctx, n.Ref)
		}
		if err == nil && (ticket.Resolved != nil || ticket.State() == "Done") {
			var booked bool
			booked, err = a.tickets.HasTaskWork(ctx, n.Ref, n.ID)
			if err == nil && booked {
				if _, finishErr := a.svc.Finish(ctx, claimsJSON, n.ID, tasks.StatusDone,
					"YouTrack already confirms Done and a time booking for this task.", agent); finishErr != nil {
					return mcp.TaskNext{}, false, a.safe("recover ticket", finishErr)
				}
				continue
			}
			if err == nil {
				err = errors.New("ticket is already resolved or Done")
			}
		}
		if err != nil {
			if _, finishErr := a.svc.Finish(ctx, claimsJSON, n.ID, tasks.StatusNeedsInput,
				"Ticket "+n.Ref+" cannot be started: "+err.Error()+". Please clarify the ticket state or access.", agent); finishErr != nil {
				return mcp.TaskNext{}, false, a.safe("park ticket", finishErr)
			}
			continue
		}
		if err := a.svc.SetTicketSnapshot(ctx, claimsJSON, n.ID, agent, ticket.Updated, ticket.Summary, ticket.State()); err != nil {
			return mcp.TaskNext{}, false, a.safe("ticket snapshot", err)
		}
		out := convert[mcp.TaskNext](n)
		out.TicketSummary, out.TicketState, out.TicketDescription = ticket.Summary, ticket.State(), ticket.Description
		return out, true, nil
	}
	return mcp.TaskNext{}, false, errors.New("too many ticket tasks were parked in one request")
}

func (a mcpTasksAdapter) Add(ctx context.Context, claimsJSON, listID string, item mcp.TaskNewItem) (mcp.TaskItem, error) {
	it, err := a.svc.Add(ctx, claimsJSON, listID, convert[tasks.NewItem](item))
	return convert[mcp.TaskItem](it), a.safe("add", err)
}

func (a mcpTasksAdapter) Remove(ctx context.Context, claimsJSON, itemID string) error {
	return a.safe("remove", a.svc.Remove(ctx, claimsJSON, itemID))
}

func (a mcpTasksAdapter) ReorderOpen(ctx context.Context, claimsJSON, listID string, order []int) error {
	return a.safe("reorder", a.svc.ReorderOpen(ctx, claimsJSON, listID, order))
}

func (a mcpTasksAdapter) Finish(ctx context.Context, claimsJSON, itemID, status, note, agent string, minutes int, workText string) (mcp.TaskItem, error) {
	if status == tasks.StatusDone {
		claim, err := a.svc.TicketClaim(ctx, claimsJSON, itemID, agent)
		if err != nil {
			return mcp.TaskItem{}, a.safe("ticket claim", err)
		}
		if _, err := tickets.Normalize(claim.Ref); err == nil {
			if minutes < 5 || minutes%5 != 0 || strings.TrimSpace(workText) == "" {
				return mcp.TaskItem{}, fmt.Errorf("%w: a ticket task requires measured duration_minutes (at least 5, rounded to 5) and work_text", tasks.ErrInvalid)
			}
			var ticket tickets.TaskTicket
			if a.tickets == nil {
				err = errors.New("server-wide YouTrack connection is unavailable")
			} else {
				ticket, err = a.tickets.ReadTaskTicket(ctx, claim.Ref)
			}
			if err == nil && claim.TicketUpdatedMS == nil {
				err = errors.New("ticket was not checked before work began")
			}
			if err == nil && (ticket.Updated != *claim.TicketUpdatedMS || ticket.Summary != claim.TicketSummary || ticket.State() != claim.TicketState || ticket.Resolved != nil) {
				var booked bool
				booked, err = a.tickets.TaskWorkBooked(ctx, claim.Ref, claim.ID, minutes)
				if err == nil && !booked {
					err = errors.New("ticket changed since it was taken; review the live status and changes")
				}
			}
			if err == nil {
				err = a.tickets.CompleteTaskTicket(ctx, claim.Ref, claim.ID, workText, minutes)
			}
			if err != nil {
				it, finishErr := a.svc.Finish(ctx, claimsJSON, itemID, tasks.StatusNeedsInput,
					"Ticket "+claim.Ref+" could not be completed: "+err.Error()+". Please resolve the conflict or access and retry.", agent)
				return convert[mcp.TaskItem](it), a.safe("park ticket", finishErr)
			}
		}
	}
	it, err := a.svc.Finish(ctx, claimsJSON, itemID, status, note, agent)
	return convert[mcp.TaskItem](it), a.safe("finish", err)
}

func (a mcpTasksAdapter) Note(ctx context.Context, claimsJSON, listID, itemID, entry string) error {
	return a.safe("note", a.svc.Note(ctx, claimsJSON, listID, itemID, entry))
}

func (a mcpTasksAdapter) Answer(ctx context.Context, claimsJSON, itemID, answer string) (mcp.TaskItem, error) {
	it, err := a.svc.Answer(ctx, claimsJSON, itemID, answer)
	return convert[mcp.TaskItem](it), a.safe("answer", err)
}

func (a mcpTasksAdapter) Close(ctx context.Context, claimsJSON, listID string) (string, error) {
	r, err := a.svc.Close(ctx, claimsJSON, listID)
	return r, a.safe("close", err)
}
