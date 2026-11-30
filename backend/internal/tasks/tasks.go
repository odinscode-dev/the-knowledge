// Package tasks holds task lists agents work through on their own: many small
// tasks, one instruction and one set of rules for all of them, a log per list, and a
// final report when the list is closed. Every read and write runs in the caller's
// transaction (db.WithUser); migration 0064 decides who sees and changes what.
package tasks

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// Caller-facing errors.
var (
	ErrNotFound = errors.New("no such task list or task, or you cannot see it")
	ErrInvalid  = errors.New("invalid")
	ErrClosed   = errors.New("this task list is closed")
)

// Limits.
const (
	MaxItems = 500
	// Lease is how long a taken task stays reserved for the agent that took it; after
	// that another agent (or a later session) may take it again.
	Lease      = 2 * time.Hour
	logInView  = 200
	reportNote = 2000
)

// Task states.
const (
	StatusOpen       = "open"
	StatusInProgress = "in_progress"
	StatusDone       = "done"
	StatusNeedsInput = "needs_input"
	StatusFailed     = "failed"
)

// NewItem is one task of a new list.
type NewItem struct {
	Ref       string   `json:"ref"`
	Title     string   `json:"title"`
	Body      string   `json:"body"`
	DependsOn []int    `json:"depends_on,omitempty"`
	Criteria  []string `json:"criteria,omitempty"`
	Checks    []string `json:"checks,omitempty"`
}

// NewList is a list to create.
type NewList struct {
	Title        string
	Instructions string
	Rules        string
	Items        []NewItem
}

// Add appends an open task to an existing list.
func (s *Service) Add(ctx context.Context, claimsJSON, listID string, item NewItem) (Item, error) {
	if strings.TrimSpace(item.Title) == "" {
		return Item{}, fmt.Errorf("%w: task title is required", ErrInvalid)
	}
	var out Item
	deps := item.DependsOn
	if deps == nil {
		deps = []int{}
	}
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var position int
		if err := tx.QueryRow(ctx, `select coalesce(max(position), 0) + 1 from public.task_items where list_id = $1::uuid`, listID).Scan(&position); err != nil {
			return err
		}
		for _, dep := range item.DependsOn {
			if dep < 1 || dep >= position {
				return fmt.Errorf("%w: dependency %d does not exist", ErrInvalid, dep)
			}
		}
		err := tx.QueryRow(ctx, `insert into public.task_items (list_id, position, ref, title, body, depends_on, criteria, checks)
			select $1::uuid, $2, $3, $4, $5, $6, $7, $8 where exists (select 1 from public.task_lists where id = $1::uuid and owner_user_id = auth.uid() and status = 'open')
			returning id::text, list_id::text, position, ref, title, body, depends_on, criteria, checks, status, note, answer, claimed_by, lease_until, updated_at`,
			listID, position, clean(item.Ref, 100), clean(item.Title, 500), clean(item.Body, 20000), deps, cleanLines(item.Criteria, 100), cleanLines(item.Checks, 100)).Scan(&out.ID, &out.ListID, &out.Position, &out.Ref, &out.Title, &out.Body, &out.DependsOn, &out.Criteria, &out.Checks, &out.Status, &out.Note, &out.Answer, &out.ClaimedBy, &out.LeaseUntil, &out.UpdatedAt)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `insert into public.task_log (list_id, item_id, kind, entry) values ($1::uuid, $2::uuid, 'note', $3)`, listID, out.ID, "Added open task.")
		return err
	})
	return out, mapErr(err)
}

// Remove deletes an unclaimed open task and closes the position gap.
func (s *Service) Remove(ctx context.Context, claimsJSON, itemID string) error {
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var listID string
		var position int
		var status string
		if err := tx.QueryRow(ctx, `select i.list_id::text, i.position, i.status from public.task_items i join public.task_lists l on l.id=i.list_id where i.id=$1::uuid and l.owner_user_id=auth.uid() and l.status='open'`, itemID).Scan(&listID, &position, &status); err != nil {
			return err
		}
		if status != StatusOpen {
			return fmt.Errorf("%w: only an unstarted open task can be removed", ErrInvalid)
		}
		if _, err := tx.Exec(ctx, `delete from public.task_items where id=$1::uuid`, itemID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `update public.task_items set position=position-1 where list_id=$1::uuid and position>$2`, listID, position)
		if err == nil {
			_, err = tx.Exec(ctx, `insert into public.task_log (list_id, kind, entry) values ($1::uuid, 'note', $2)`, listID, fmt.Sprintf("Removed open task at position %d.", position))
		}
		return err
	})
	return mapErr(err)
}

// ReorderOpen changes the order of open tasks. Started and finished tasks stay protected.
func (s *Service) ReorderOpen(ctx context.Context, claimsJSON, listID string, order []int) error {
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select position, depends_on from public.task_items where list_id=$1::uuid and status='open' order by position`, listID)
		if err != nil {
			return err
		}
		defer rows.Close()
		var open []int
		for rows.Next() {
			var p int
			var deps []int
			if err := rows.Scan(&p, &deps); err != nil {
				return err
			}
			if len(deps) > 0 {
				return fmt.Errorf("%w: reorder is not allowed while open tasks have dependencies", ErrInvalid)
			}
			open = append(open, p)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(open) != len(order) {
			return fmt.Errorf("%w: order must contain every open task exactly once", ErrInvalid)
		}
		seen := map[int]bool{}
		for _, p := range order {
			if seen[p] || !containsInt(open, p) {
				return fmt.Errorf("%w: order contains an invalid or duplicate position", ErrInvalid)
			}
			seen[p] = true
		}
		var owner bool
		if err := tx.QueryRow(ctx, `select exists(select 1 from public.task_lists where id=$1::uuid and owner_user_id=auth.uid() and status='open')`, listID).Scan(&owner); err != nil {
			return err
		}
		if !owner {
			return pgx.ErrNoRows
		}
		if _, err := tx.Exec(ctx, `update public.task_items set position=position+10000 where list_id=$1::uuid and status='open'`, listID); err != nil {
			return err
		}
		for i, old := range order {
			if _, err := tx.Exec(ctx, `update public.task_items set position=$3 where list_id=$1::uuid and position=$2`, listID, old+10000, open[i]); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `insert into public.task_log (list_id, kind, entry) values ($1::uuid, 'note', $2)`, listID, fmt.Sprintf("Reordered %d open task(s).", len(order)))
		return err
	})
	return mapErr(err)
}

func containsInt(values []int, want int) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

// Counts are the tasks of a list by state.
type Counts struct {
	Open       int `json:"open"`
	InProgress int `json:"in_progress"`
	Done       int `json:"done"`
	NeedsInput int `json:"needs_input"`
	Failed     int `json:"failed"`
	Total      int `json:"total"`
}

// Summary is a list without its tasks.
type Summary struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	Status    string     `json:"status"`
	Counts    Counts     `json:"counts"`
	CreatedAt time.Time  `json:"created_at"`
	ClosedAt  *time.Time `json:"closed_at,omitempty"`
}

// Item is one task.
type Item struct {
	ID              string     `json:"id"`
	ListID          string     `json:"list_id"`
	Position        int        `json:"position"`
	Ref             string     `json:"ref,omitempty"`
	Title           string     `json:"title"`
	Body            string     `json:"body,omitempty"`
	DependsOn       []int      `json:"depends_on,omitempty"`
	Criteria        []string   `json:"criteria,omitempty"`
	Checks          []string   `json:"checks,omitempty"`
	Status          string     `json:"status"`
	Note            string     `json:"note,omitempty"`
	Answer          string     `json:"answer,omitempty"`
	ClaimedBy       string     `json:"claimed_by,omitempty"`
	LeaseUntil      *time.Time `json:"lease_until,omitempty"`
	UpdatedAt       time.Time  `json:"updated_at"`
	TicketUpdatedMS *int64     `json:"ticket_updated_ms,omitempty"`
	TicketSummary   string     `json:"ticket_summary,omitempty"`
	TicketState     string     `json:"ticket_state,omitempty"`
}

// LogEntry is one line of a list's log.
type LogEntry struct {
	At     time.Time `json:"at"`
	Kind   string    `json:"kind"`
	ItemID string    `json:"item_id,omitempty"`
	Ref    string    `json:"ref,omitempty"`
	Entry  string    `json:"entry"`
}

// Detail is a list with its tasks and the latest log.
type Detail struct {
	Summary
	Instructions string     `json:"instructions"`
	Rules        string     `json:"rules"`
	Report       string     `json:"report,omitempty"`
	Items        []Item     `json:"items"`
	Log          []LogEntry `json:"log"`
}

// Next is a task handed to an agent, with what applies to all tasks of its list.
type Next struct {
	Item
	ListTitle    string    `json:"list_title"`
	Instructions string    `json:"instructions"`
	Rules        string    `json:"rules"`
	Remaining    int       `json:"remaining"`
	Blocked      []Blocked `json:"blocked,omitempty"`
}

// Blocked explains why an open task cannot be handed out yet.
type Blocked struct {
	Position int    `json:"position"`
	Title    string `json:"title"`
	Reason   string `json:"reason"`
}

// Service reads and writes task lists.
type Service struct{ db *db.DB }

// New returns a Service.
func New(database *db.DB) *Service { return &Service{db: database} }

func clean(s string, max int) string {
	s = strings.TrimSpace(s)
	if len([]rune(s)) > max {
		s = string([]rune(s)[:max])
	}
	return s
}

// Create stores a new list with its tasks, in the given order.
func (s *Service) Create(ctx context.Context, claimsJSON string, nl NewList) (Summary, error) {
	title := clean(nl.Title, 200)
	if title == "" {
		return Summary{}, fmt.Errorf("%w: title is required", ErrInvalid)
	}
	if len(nl.Items) == 0 || len(nl.Items) > MaxItems {
		return Summary{}, fmt.Errorf("%w: a list needs 1 to %d tasks", ErrInvalid, MaxItems)
	}
	var id string
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		if err := validateDependencies(nl.Items); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `insert into public.task_lists (title, instructions, rules) values ($1, $2, $3) returning id::text`,
			title, clean(nl.Instructions, 20000), clean(nl.Rules, 5000)).Scan(&id); err != nil {
			return err
		}
		for i, it := range nl.Items {
			t := clean(it.Title, 500)
			if t == "" {
				return fmt.Errorf("%w: task %d has no title", ErrInvalid, i+1)
			}
			deps := it.DependsOn
			if deps == nil {
				deps = []int{}
			}
			if _, err := tx.Exec(ctx, `insert into public.task_items (list_id, position, ref, title, body, depends_on, criteria, checks) values ($1::uuid, $2, $3, $4, $5, $6, $7, $8)`,
				id, i+1, clean(it.Ref, 100), t, clean(it.Body, 20000), deps, cleanLines(it.Criteria, 100), cleanLines(it.Checks, 100)); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `insert into public.task_log (list_id, kind, entry) values ($1::uuid, 'note', $2)`,
			id, fmt.Sprintf("List created with %d task(s).", len(nl.Items)))
		return err
	})
	if err != nil {
		return Summary{}, err
	}
	return s.summary(ctx, claimsJSON, id)
}

func cleanLines(lines []string, max int) []string {
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if v := clean(line, max); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func validateDependencies(items []NewItem) error {
	for i, item := range items {
		seen := map[int]bool{}
		for _, dep := range item.DependsOn {
			if dep < 1 || dep > len(items) || dep == i+1 || seen[dep] {
				return fmt.Errorf("%w: task %d has invalid dependency %d", ErrInvalid, i+1, dep)
			}
			seen[dep] = true
		}
	}
	state := make([]uint8, len(items)+1)
	var visit func(int) error
	visit = func(n int) error {
		if state[n] == 1 {
			return fmt.Errorf("%w: task dependencies contain a cycle", ErrInvalid)
		}
		if state[n] == 2 {
			return nil
		}
		state[n] = 1
		for _, dep := range items[n-1].DependsOn {
			if err := visit(dep); err != nil {
				return err
			}
		}
		state[n] = 2
		return nil
	}
	for i := range items {
		if err := visit(i + 1); err != nil {
			return err
		}
	}
	return nil
}

const countsSQL = `
	select count(*) filter (where status = 'open'), count(*) filter (where status = 'in_progress'),
	       count(*) filter (where status = 'done'), count(*) filter (where status = 'needs_input'),
	       count(*) filter (where status = 'failed'), count(*)
	from public.task_items where list_id = $1::uuid`

func scanCounts(row pgx.Row) (Counts, error) {
	var c Counts
	err := row.Scan(&c.Open, &c.InProgress, &c.Done, &c.NeedsInput, &c.Failed, &c.Total)
	return c, err
}

func (s *Service) summary(ctx context.Context, claimsJSON, id string) (Summary, error) {
	var out Summary
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `select id::text, title, status, created_at, closed_at from public.task_lists where id = $1::uuid`, id).
			Scan(&out.ID, &out.Title, &out.Status, &out.CreatedAt, &out.ClosedAt); err != nil {
			return err
		}
		var err error
		out.Counts, err = scanCounts(tx.QueryRow(ctx, countsSQL, id))
		return err
	})
	return out, mapErr(err)
}

// Lists returns the caller's lists (open first, newest first); closed ones too when asked.
func (s *Service) Lists(ctx context.Context, claimsJSON string, withClosed bool) ([]Summary, error) {
	out := []Summary{}
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			select id::text, title, status, created_at, closed_at from public.task_lists
			where owner_user_id = auth.uid() and ($1 or status = 'open') order by (status = 'open') desc, created_at desc limit 200`, withClosed)
		if err != nil {
			return err
		}
		for rows.Next() {
			var sm Summary
			if err := rows.Scan(&sm.ID, &sm.Title, &sm.Status, &sm.CreatedAt, &sm.ClosedAt); err != nil {
				rows.Close()
				return err
			}
			out = append(out, sm)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for i := range out {
			if out[i].Counts, err = scanCounts(tx.QueryRow(ctx, countsSQL, out[i].ID)); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

// Get returns a list with all tasks and its latest log.
func (s *Service) Get(ctx context.Context, claimsJSON, id string) (Detail, error) {
	var d Detail
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var report *string
		if err := tx.QueryRow(ctx, `select id::text, title, status, created_at, closed_at, instructions, rules, report from public.task_lists where id = $1::uuid`, id).
			Scan(&d.ID, &d.Title, &d.Status, &d.CreatedAt, &d.ClosedAt, &d.Instructions, &d.Rules, &report); err != nil {
			return err
		}
		if report != nil {
			d.Report = *report
		}
		var err error
		if d.Counts, err = scanCounts(tx.QueryRow(ctx, countsSQL, id)); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			select id::text, list_id::text, position, ref, title, body, depends_on, criteria, checks, status, note, answer, claimed_by, lease_until, updated_at,
			       ticket_updated_ms, ticket_summary, ticket_state
			from public.task_items where list_id = $1::uuid order by position`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var it Item
			if err := rows.Scan(&it.ID, &it.ListID, &it.Position, &it.Ref, &it.Title, &it.Body, &it.DependsOn, &it.Criteria, &it.Checks, &it.Status, &it.Note, &it.Answer, &it.ClaimedBy, &it.LeaseUntil, &it.UpdatedAt, &it.TicketUpdatedMS, &it.TicketSummary, &it.TicketState); err != nil {
				rows.Close()
				return err
			}
			d.Items = append(d.Items, it)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		lrows, err := tx.Query(ctx, `
			select l.at, l.kind, coalesce(l.item_id::text, ''), coalesce(i.ref, ''), l.entry
			from public.task_log l left join public.task_items i on i.id = l.item_id
			where l.list_id = $1::uuid order by l.at desc, l.id desc limit $2`, id, logInView)
		if err != nil {
			return err
		}
		defer lrows.Close()
		for lrows.Next() {
			var e LogEntry
			if err := lrows.Scan(&e.At, &e.Kind, &e.ItemID, &e.Ref, &e.Entry); err != nil {
				return err
			}
			d.Log = append(d.Log, e)
		}
		return lrows.Err()
	})
	if d.Items == nil {
		d.Items = []Item{}
	}
	return d, mapErr(err)
}

// TakeNext reserves the next open task of a list for the calling agent (a task whose
// reservation ran out counts as open again). ok is false when nothing is left to take.
func (s *Service) TakeNext(ctx context.Context, claimsJSON, listID, agent string) (Next, bool, error) {
	var n Next
	found := false
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var status string
		if err := tx.QueryRow(ctx, `select title, instructions, rules, status from public.task_lists where id = $1::uuid and owner_user_id = auth.uid()`, listID).
			Scan(&n.ListTitle, &n.Instructions, &n.Rules, &status); err != nil {
			return err
		}
		if status != "open" {
			return ErrClosed
		}
		err := tx.QueryRow(ctx, `
			update public.task_items set status = 'in_progress', claimed_by = $2, lease_until = now() + $3::interval, updated_at = now()
			where id = (
				select id from public.task_items
				where list_id = $1::uuid and (status = 'open' or (status = 'in_progress' and lease_until < now()))
				  and not exists (select 1 from unnest(depends_on) dep where not exists (select 1 from public.task_items d where d.list_id = task_items.list_id and d.position = dep and d.status = 'done'))
				order by position limit 1 for update skip locked)
			returning id::text, list_id::text, position, ref, title, body, depends_on, criteria, checks, status, note, answer, claimed_by, lease_until, updated_at
		`, listID, clean(agent, 100), fmt.Sprintf("%d seconds", int(Lease.Seconds()))).
			Scan(&n.ID, &n.ListID, &n.Position, &n.Ref, &n.Title, &n.Body, &n.DependsOn, &n.Criteria, &n.Checks, &n.Status, &n.Note, &n.Answer, &n.ClaimedBy, &n.LeaseUntil, &n.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			rows, qerr := tx.Query(ctx, `select position, title, depends_on from public.task_items where list_id = $1::uuid and status = 'open' order by position`, listID)
			if qerr != nil {
				return qerr
			}
			defer rows.Close()
			for rows.Next() {
				var position int
				var title string
				var deps []int
				if qerr := rows.Scan(&position, &title, &deps); qerr != nil {
					return qerr
				}
				missing := make([]string, 0, len(deps))
				for _, dep := range deps {
					var state string
					if qerr := tx.QueryRow(ctx, `select status from public.task_items where list_id = $1::uuid and position = $2`, listID, dep).Scan(&state); qerr != nil || state != StatusDone {
						if qerr != nil {
							missing = append(missing, fmt.Sprintf("task %d (missing)", dep))
						} else {
							missing = append(missing, fmt.Sprintf("task %d (%s)", dep, state))
						}
					}
				}
				if len(missing) > 0 {
					n.Blocked = append(n.Blocked, Blocked{Position: position, Title: title, Reason: "waiting for " + strings.Join(missing, ", ")})
				}
			}
			if qerr := rows.Err(); qerr != nil {
				return qerr
			}
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		entry := "Started"
		if n.ClaimedBy != "" {
			entry += " by " + n.ClaimedBy
		}
		if _, err := tx.Exec(ctx, `insert into public.task_log (list_id, item_id, kind, entry) values ($1::uuid, $2::uuid, 'started', $3)`, listID, n.ID, entry+"."); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `select count(*) from public.task_items where list_id = $1::uuid and status = 'open'`, listID).Scan(&n.Remaining)
	})
	return n, found, mapErr(err)
}

// TicketClaim returns only the caller's active reservation. External side effects
// must never happen for a task already taken by another agent or closed.
func (s *Service) TicketClaim(ctx context.Context, claimsJSON, itemID, agent string) (Item, error) {
	var it Item
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select i.id::text, i.list_id::text, i.ref, i.status, i.claimed_by,
			i.ticket_updated_ms, i.ticket_summary, i.ticket_state
			from public.task_items i join public.task_lists l on l.id=i.list_id
			where i.id=$1::uuid and l.owner_user_id=auth.uid() and l.status='open'
			and i.status='in_progress' and ($2='' or i.claimed_by=$2)`, itemID, clean(agent, 100)).
			Scan(&it.ID, &it.ListID, &it.Ref, &it.Status, &it.ClaimedBy,
				&it.TicketUpdatedMS, &it.TicketSummary, &it.TicketState)
	})
	return it, mapErr(err)
}

// SetTicketSnapshot records what YouTrack said at the start of this reservation.
func (s *Service) SetTicketSnapshot(ctx context.Context, claimsJSON, itemID, agent string, updated int64, summary, state string) error {
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		ct, err := tx.Exec(ctx, `update public.task_items i set ticket_updated_ms=$3, ticket_summary=$4, ticket_state=$5
			from public.task_lists l where i.id=$1::uuid and l.id=i.list_id and l.owner_user_id=auth.uid()
			and l.status='open' and i.status='in_progress' and ($2='' or i.claimed_by=$2)`,
			itemID, clean(agent, 100), updated, clean(summary, 500), clean(state, 100))
		if err != nil {
			return err
		}
		if ct.RowsAffected() != 1 {
			return ErrNotFound
		}
		return nil
	})
	return mapErr(err)
}

// Finish records a task's outcome: done, needs_input (parked for the user, with the
// question in note) or failed (with the reason).
//
// Only a task in progress can be finished, so one already done, parked or failed
// is not silently overwritten. With agent (the name given to TakeNext), only that
// agent's own reservation: a task whose lease ran out and that another agent took
// since stays theirs.
func (s *Service) Finish(ctx context.Context, claimsJSON, itemID, status, note, agent string) (Item, error) {
	if status != StatusDone && status != StatusNeedsInput && status != StatusFailed {
		return Item{}, fmt.Errorf("%w: status must be done, needs_input or failed", ErrInvalid)
	}
	note = clean(note, 20000)
	if status != StatusDone && note == "" {
		return Item{}, fmt.Errorf("%w: say in note what the user should decide, or why it failed", ErrInvalid)
	}
	var it Item
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		agent := clean(agent, 100)
		err := tx.QueryRow(ctx, `
			update public.task_items i set status = $2, note = $3, lease_until = null, updated_at = now()
			from public.task_lists l
			where i.id = $1::uuid and l.id = i.list_id and l.owner_user_id = auth.uid() and l.status = 'open'
			  and i.status = 'in_progress' and ($4 = '' or i.claimed_by = $4)
			returning i.id::text, i.list_id::text, i.position, i.ref, i.title, i.status, i.note
		`, itemID, status, note, agent).Scan(&it.ID, &it.ListID, &it.Position, &it.Ref, &it.Title, &it.Status, &it.Note)
		if errors.Is(err, pgx.ErrNoRows) {
			var current, holder string
			if qerr := tx.QueryRow(ctx, `
				select i.status, i.claimed_by from public.task_items i join public.task_lists l on l.id = i.list_id
				where i.id = $1::uuid and l.owner_user_id = auth.uid() and l.status = 'open'
			`, itemID).Scan(&current, &holder); qerr == nil {
				if current == StatusInProgress {
					return fmt.Errorf("%w: your reservation ran out and %q has taken this task since — take the next one", ErrInvalid, holder)
				}
				return fmt.Errorf("%w: the task is %s, not in progress — take it with next_task first", ErrInvalid, current)
			}
		}
		if err != nil {
			return err
		}
		entry := note
		if entry == "" {
			entry = "Done."
		}
		_, err = tx.Exec(ctx, `insert into public.task_log (list_id, item_id, kind, entry) values ($1::uuid, $2::uuid, $3, $4)`, it.ListID, it.ID, status, entry)
		return err
	})
	return it, mapErr(err)
}

// Note writes a line into a list's log, optionally about one task.
func (s *Service) Note(ctx context.Context, claimsJSON, listID, itemID, entry string) error {
	entry = clean(entry, 20000)
	if entry == "" {
		return fmt.Errorf("%w: the note is empty", ErrInvalid)
	}
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var item any
		if itemID != "" {
			var ok bool
			if err := tx.QueryRow(ctx, `select exists (select 1 from public.task_items where id = $1::uuid and list_id = $2::uuid)`, itemID, listID).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return pgx.ErrNoRows
			}
			item = itemID
		}
		tag, err := tx.Exec(ctx, `
			insert into public.task_log (list_id, item_id, kind, entry)
			select $1::uuid, $2::uuid, 'note', $3 where exists (select 1 from public.task_lists where id = $1::uuid and owner_user_id = auth.uid())
		`, listID, item, entry)
		if err == nil && tag.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		return err
	})
	return mapErr(err)
}

// Answer gives a parked task the user's answer and puts it back into the list.
func (s *Service) Answer(ctx context.Context, claimsJSON, itemID, answer string) (Item, error) {
	answer = clean(answer, 20000)
	if answer == "" {
		return Item{}, fmt.Errorf("%w: the answer is empty", ErrInvalid)
	}
	var it Item
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			update public.task_items i set status = 'open', answer = $2, claimed_by = '', lease_until = null, updated_at = now()
			from public.task_lists l
			where i.id = $1::uuid and l.id = i.list_id and l.owner_user_id = auth.uid() and l.status = 'open'
			  and i.status in ('needs_input', 'failed')
			returning i.id::text, i.list_id::text, i.position, i.ref, i.title, i.status, i.note, i.answer
		`, itemID, answer).Scan(&it.ID, &it.ListID, &it.Position, &it.Ref, &it.Title, &it.Status, &it.Note, &it.Answer); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `insert into public.task_log (list_id, item_id, kind, entry) values ($1::uuid, $2::uuid, 'answered', $3)`, it.ListID, it.ID, "Answer: "+answer)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Item{}, errors.New("no such task waiting for an answer (only a parked or failed task can be answered)")
	}
	return it, mapErr(err)
}

// Close ends a list and stores its final report, built from the tasks and the log.
// Open tasks may remain; the report names them.
func (s *Service) Close(ctx context.Context, claimsJSON, listID string) (string, error) {
	d, err := s.Get(ctx, claimsJSON, listID)
	if err != nil {
		return "", err
	}
	if d.Status == "closed" {
		return d.Report, nil
	}
	full, err := s.fullLog(ctx, claimsJSON, listID)
	if err != nil {
		return "", err
	}
	report := Report(d, full, time.Now())
	err = s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `update public.task_lists set status = 'closed', closed_at = now(), report = $2 where id = $1::uuid and owner_user_id = auth.uid() and status = 'open'`, listID, report)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		_, err = tx.Exec(ctx, `insert into public.task_log (list_id, kind, entry) values ($1::uuid, 'closed', 'List closed; report stored.')`, listID)
		return err
	})
	return report, mapErr(err)
}

func (s *Service) fullLog(ctx context.Context, claimsJSON, listID string) ([]LogEntry, error) {
	var out []LogEntry
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			select l.at, l.kind, coalesce(l.item_id::text, ''), coalesce(i.ref, ''), l.entry
			from public.task_log l left join public.task_items i on i.id = l.item_id
			where l.list_id = $1::uuid order by l.at, l.id`, listID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e LogEntry
			if err := rows.Scan(&e.At, &e.Kind, &e.ItemID, &e.Ref, &e.Entry); err != nil {
				return err
			}
			out = append(out, e)
		}
		return rows.Err()
	})
	return out, err
}

// Report renders the final report of a list as markdown.
func Report(d Detail, log []LogEntry, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Report: %s\n\n", d.Title)
	fmt.Fprintf(&b, "Created %s, closed %s. %d task(s): %d done, %d waiting for the user, %d failed, %d not done.\n",
		d.CreatedAt.Format("2006-01-02 15:04"), now.Format("2006-01-02 15:04"), d.Counts.Total, d.Counts.Done, d.Counts.NeedsInput, d.Counts.Failed, d.Counts.Open+d.Counts.InProgress)
	if d.Instructions != "" {
		fmt.Fprintf(&b, "\n## Instruction\n\n%s\n", d.Instructions)
	}
	section := func(title, status string) {
		var lines []string
		for _, it := range d.Items {
			if it.Status != status && !(status == StatusOpen && it.Status == StatusInProgress) {
				continue
			}
			line := "- " + label(it)
			if it.Note != "" {
				line += ": " + oneLine(it.Note, reportNote)
			}
			if it.Answer != "" {
				line += " (answer: " + oneLine(it.Answer, reportNote) + ")"
			}
			lines = append(lines, line)
		}
		if len(lines) > 0 {
			fmt.Fprintf(&b, "\n## %s (%d)\n\n%s\n", title, len(lines), strings.Join(lines, "\n"))
		}
	}
	section("Done", StatusDone)
	section("Waiting for the user", StatusNeedsInput)
	section("Failed", StatusFailed)
	section("Not done", StatusOpen)
	if len(log) > 0 {
		b.WriteString("\n## Log\n\n")
		for _, e := range log {
			ref := ""
			if e.Ref != "" {
				ref = " [" + e.Ref + "]"
			}
			fmt.Fprintf(&b, "- %s %s%s: %s\n", e.At.Format("2006-01-02 15:04"), e.Kind, ref, oneLine(e.Entry, reportNote))
		}
	}
	return b.String()
}

func label(it Item) string {
	if it.Ref != "" {
		return it.Ref + " " + it.Title
	}
	return it.Title
}

func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len([]rune(s)) > max {
		s = string([]rune(s)[:max]) + "…"
	}
	return s
}

func mapErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, pgx.ErrNoRows):
		return ErrNotFound
	case strings.Contains(err.Error(), "invalid input syntax for type uuid"):
		return ErrNotFound
	}
	return err
}
