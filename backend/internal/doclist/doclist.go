// Package doclist lists documents page by page, without a search term:
// id, title, departments and status per document.
// It exists so an agent can go through the whole visible corpus — for example to
// file the documents sitting in Public under their topic departments — which
// search_knowledge cannot do (at most 50 hits, no paging, and a query is needed).
// The web interface browses a department with it.
//
// Everything runs under the caller's row-level security, so a caller only ever
// learns of documents and departments they may already see.
//
// Paging is keyset-based, not offset-based: the cursor names the last document
// returned (its sort value and id), and the next page continues after it in the
// chosen order. Filing documents under other departments while paging through a
// department therefore never makes a page skip or repeat a document, which an
// offset would. The order is the creation time unless another is chosen — the
// change time or the title, each ascending or descending — always with
// the id as the tie-breaker, so the order is total and a cursor unambiguous.
package doclist

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
)

const (
	// DefaultLimit is the page size when the caller names none.
	DefaultLimit = 50
	// MaxLimit caps a page.
	MaxLimit = 200
)

// ErrInvalidCursor is returned for a cursor this package did not issue, or one
// issued for a different order than the one asked for now.
var ErrInvalidCursor = errors.New("invalid cursor")

// ErrInvalidSort is returned for a sort key other than the Sort constants.
var ErrInvalidSort = errors.New("invalid sort")

// ErrInvalidOrder is returned for an order other than the Order constants.
var ErrInvalidOrder = errors.New("invalid order")

// UnknownDepartmentError names a department reference (id or name) that matched
// no department the caller may see.
type UnknownDepartmentError struct{ Ref string }

func (e UnknownDepartmentError) Error() string {
	return fmt.Sprintf("unknown department: %q", e.Ref)
}

// Sort names the column a page is ordered by.
type Sort string

const (
	// SortCreated orders by creation time (the default).
	SortCreated Sort = "created"
	// SortUpdated orders by the last change, or the creation time if never changed.
	SortUpdated Sort = "updated"
	// SortTitle orders by title, in dictionary order (case and accents do not
	// separate otherwise equal words).
	SortTitle Sort = "title"
)

// Order is the direction of a Sort.
type Order string

const (
	// OrderAsc is oldest first, or A to Z (the default).
	OrderAsc Order = "asc"
	// OrderDesc is newest first, or Z to A.
	OrderDesc Order = "desc"
)

// ParseSort accepts "" (the default) and the Sort constants.
func ParseSort(s string) (Sort, error) {
	switch Sort(s) {
	case "", SortCreated:
		return SortCreated, nil
	case SortUpdated, SortTitle:
		return Sort(s), nil
	default:
		return "", ErrInvalidSort
	}
}

// ParseOrder accepts "" (the default) and the Order constants.
func ParseOrder(s string) (Order, error) {
	switch Order(s) {
	case "", OrderAsc:
		return OrderAsc, nil
	case OrderDesc:
		return OrderDesc, nil
	default:
		return "", ErrInvalidOrder
	}
}

// Query selects a page. The zero value lists the first DefaultLimit documents,
// oldest first.
type Query struct {
	// Departments restricts the list to documents filed under any of them (each
	// an id or a name); empty means no restriction. Several are the same scope
	// the search takes, so browsing and searching filter alike.
	Departments []string
	// Title keeps only documents whose title contains it, ignoring case.
	Title string
	// Filter narrows by approval, validity and attachments, the same way the
	// search does.
	Filter docfilter.Filter
	// Sort is the column to order by; empty means SortCreated.
	Sort Sort
	// Order is the direction; empty means OrderAsc.
	Order Order
	// Limit is the page size; 0 means DefaultLimit, more than MaxLimit is cut to it.
	Limit int
	// After is the NextCursor of the previous page, asked for with the same Sort
	// and Order; empty starts at the beginning.
	After string
}

// Department is a department a document is filed under.
type Department struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Document is one row of the list.
type Document struct {
	DocumentID  string       `json:"document_id"`
	Title       string       `json:"title"`
	Departments []Department `json:"departments"`
	// Approved is false for a draft (only creator and admin/supervisor see it),
	// whether it waits for a decision or was rejected (Rejected).
	Approved bool `json:"approved"`
	// Status is approved, pending or rejected: the one word for where the document stands.
	Status string `json:"status"`
	// Valid is false once the document was invalidated by hand.
	Valid bool `json:"valid"`
	// Expired is true when valid_until has passed.
	Expired bool `json:"expired"`
	// ChunkCount is how many search passages the document is stored as; a
	// search hit names one chunk, so this tells a reader how much of the
	// document it covers.
	ChunkCount int       `json:"chunk_count"`
	CreatedAt  time.Time `json:"created_at"`
	// UpdatedAt is the last change, or the creation time if never changed.
	UpdatedAt time.Time `json:"updated_at"`
	// ValidUntil is the document's expiry, nil for none: since when an expired
	// document no longer applies.
	ValidUntil *time.Time `json:"valid_until,omitempty"`
	// InvalidatedAt, InvalidatedByName and InvalidatedReason say when, by whom
	// and why the document was marked invalid by hand; empty while it is valid,
	// and for a document invalidated before they were recorded.
	InvalidatedAt     *time.Time `json:"invalidated_at,omitempty"`
	InvalidatedByName *string    `json:"invalidated_by_name,omitempty"`
	InvalidatedReason *string    `json:"invalidated_reason,omitempty"`
	// Rejected is true for a draft an admin/supervisor rejected: it awaits its
	// revision (not a decision), and the revision puts it back to waiting.
	// RejectedAt, RejectedByName and RejectedReason say when, by whom and why.
	Rejected       bool       `json:"rejected"`
	RejectedAt     *time.Time `json:"rejected_at,omitempty"`
	RejectedByName *string    `json:"rejected_by_name,omitempty"`
	RejectedReason *string    `json:"rejected_reason,omitempty"`
}

// Page is one page of the list.
type Page struct {
	Documents []Document `json:"documents"`
	// Total counts all documents matching the filters, not only this page.
	Total int `json:"total"`
	// NextCursor is empty on the last page.
	NextCursor string `json:"next_cursor"`
}

// NormalizeLimit applies the default and the maximum.
func NormalizeLimit(limit int) int {
	switch {
	case limit <= 0:
		return DefaultLimit
	case limit > MaxLimit:
		return MaxLimit
	default:
		return limit
	}
}

// cursor is the last row of a page: its sort value (a timestamp in RFC 3339 or
// a title) and id, plus the order it was issued for. Cursors from before
// carry only CreatedAt and ID; they stand for the default order.
type cursor struct {
	Sort      Sort      `json:"s,omitempty"`
	Order     Order     `json:"o,omitempty"`
	Value     string    `json:"v,omitempty"`
	CreatedAt time.Time `json:"t,omitzero"`
	ID        string    `json:"i"`
}

func encodeCursor(c cursor) (string, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// decodeCursor reads a cursor and checks it was issued for sort and order.
func decodeCursor(s string, sort Sort, order Order) (cursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return cursor{}, ErrInvalidCursor
	}
	var c cursor
	if err := json.Unmarshal(raw, &c); err != nil || c.ID == "" {
		return cursor{}, ErrInvalidCursor
	}
	if c.Sort == "" && c.Value == "" && !c.CreatedAt.IsZero() {
		c.Sort, c.Order, c.Value = SortCreated, OrderAsc, c.CreatedAt.Format(time.RFC3339Nano)
	}
	if c.Sort != sort || c.Order != order || c.Value == "" {
		return cursor{}, ErrInvalidCursor
	}
	// Both end up in a cast (uuid, timestamptz) in the page query; a value that does
	// not cast would be a database error, not a refused cursor.
	if !uuidRE.MatchString(c.ID) {
		return cursor{}, ErrInvalidCursor
	}
	if sort != SortTitle {
		if _, err := time.Parse(time.RFC3339Nano, c.Value); err != nil {
			return cursor{}, ErrInvalidCursor
		}
	}
	return c, nil
}

// sortValue is the value of the sort column for d, as the cursor stores it.
func sortValue(d Document, sort Sort) string {
	switch sort {
	case SortUpdated:
		return d.UpdatedAt.Format(time.RFC3339Nano)
	case SortTitle:
		return d.Title
	default:
		return d.CreatedAt.Format(time.RFC3339Nano)
	}
}

// filterSQL is the shared WHERE clause of the page and the total. $1 is the
// resolved department ids (NULL for no restriction), $2 the title fragment
// (empty for none), $3 to $5 the docfilter values.
var filterSQL = `
	($1::uuid[] is null or exists (
		select 1 from public.document_departments dd
		where dd.document_id = d.id and dd.department_id = any($1::uuid[])))
	and ($2::text = '' or position(lower($2::text) in lower(d.title)) > 0)
	and ` + docfilter.SQL(3) + `
`

// filterArgs are the parameters filterSQL reads, $1 to $5.
func filterArgs(deptIDs []string, title string, f docfilter.Filter) []any {
	return append([]any{deptIDs, title}, f.Args()...)
}

// rowColumns are the columns of one Document, shared by the page and the detail.
const rowColumns = `
       d.id::text, d.title,
       d.approved_at is not null,
       d.valid,
       d.valid_until is not null and d.valid_until < now(),
       d.created_at,
       coalesce(d.changed_at, d.created_at),
       coalesce((
         select jsonb_agg(jsonb_build_object('id', dep.id, 'name', dep.name) order by dep.name)
         from public.document_departments dd
         join public.departments dep on dep.id = dd.department_id
         where dd.document_id = d.id), '[]'::jsonb),
       (select count(*) from public.document_chunks c where c.document_id = d.id)::int,
       d.valid_until, d.invalidated_at, d.invalidated_by_name, d.invalidated_reason,
       d.rejected_at, d.rejected_by_name, d.rejected_reason
`

// sortSQL is, per Sort, the column expression and the cast of the cursor value
// ($6, passed as text) to the same type. The title compares under the ICU root
// collation, spelled out so the order is dictionary order on every database,
// whatever its default collation.
var sortSQL = map[Sort]struct{ column, value string }{
	SortCreated: {`d.created_at`, `($6::text)::timestamptz`},
	SortUpdated: {`coalesce(d.changed_at, d.created_at)`, `($6::text)::timestamptz`},
	SortTitle:   {`d.title collate "und-x-icu"`, `$6::text collate "und-x-icu"`},
}

// pageSQL is the page query for sort and order. Both come from the closed sets
// above, never from the caller's text, so building it is not an injection path.
func pageSQL(sort Sort, order Order) string {
	s := sortSQL[sort]
	compare, direction := ">", "asc"
	if order == OrderDesc {
		compare, direction = "<", "desc"
	}
	return `
select ` + rowColumns + `
from public.documents d
where ` + filterSQL + `
  and ($6::text is null or (` + s.column + `, d.id) ` + compare + ` (` + s.value + `, $7::uuid))
order by ` + s.column + ` ` + direction + `, d.id ` + direction + `
limit $8
`
}

var totalSQL = `select count(*) from public.documents d where ` + filterSQL

// List returns one page of the documents the caller may see.
func List(ctx context.Context, database *db.DB, claimsJSON string, q Query) (Page, error) {
	limit := NormalizeLimit(q.Limit)
	title := strings.TrimSpace(q.Title)
	sort, err := ParseSort(string(q.Sort))
	if err != nil {
		return Page{}, err
	}
	order, err := ParseOrder(string(q.Order))
	if err != nil {
		return Page{}, err
	}

	var after *cursor
	if q.After != "" {
		c, err := decodeCursor(q.After, sort, order)
		if err != nil {
			return Page{}, err
		}
		after = &c
	}

	page := Page{Documents: []Document{}}
	err = database.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		// nil (no restriction) unless at least one department is named; blank
		// references are skipped, an unknown one is the caller's mistake.
		var deptIDs []string
		for _, raw := range q.Departments {
			ref := strings.TrimSpace(raw)
			if ref == "" {
				continue
			}
			var id string
			err := tx.QueryRow(ctx, `
				select id::text from public.departments
				where id::text = $1 or lower(name) = lower($1)
				limit 1
			`, ref).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				return UnknownDepartmentError{Ref: ref}
			}
			if err != nil {
				return err
			}
			deptIDs = append(deptIDs, id)
		}

		if err := tx.QueryRow(ctx, totalSQL, filterArgs(deptIDs, title, q.Filter)...).Scan(&page.Total); err != nil {
			return err
		}

		var afterValue, afterID *string
		if after != nil {
			afterValue, afterID = &after.Value, &after.ID
		}
		// One row more than asked for tells whether another page follows.
		args := append(filterArgs(deptIDs, title, q.Filter), afterValue, afterID, limit+1)
		rows, err := tx.Query(ctx, pageSQL(sort, order), args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			d, err := scanDocument(rows)
			if err != nil {
				return err
			}
			page.Documents = append(page.Documents, d)
		}
		return rows.Err()
	})
	if err != nil {
		return Page{}, err
	}

	if len(page.Documents) > limit {
		page.Documents = page.Documents[:limit]
		last := page.Documents[limit-1]
		next, err := encodeCursor(cursor{
			Sort: sort, Order: order, Value: sortValue(last, sort), ID: last.DocumentID,
		})
		if err != nil {
			return Page{}, err
		}
		page.NextCursor = next
	}
	return page, nil
}
