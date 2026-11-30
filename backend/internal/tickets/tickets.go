// Package tickets links documents to tickets and notices when a linked ticket is done.
// Links live in public.document_tickets under the documents' own rights
// (migration 0061). A checker asks YouTrack — with a server-side token from the
// deployment's .env, never a person's — whether linked tickets are resolved, and keeps
// the answer in knowledge.ticket_state; knowledge.ticket_hints turns that into hints
// for the caller: a resolved ticket none of whose linked documents changed since.
package tickets

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// ErrInvalid wraps a caller-facing reason.
var ErrInvalid = errors.New("invalid")

// ErrNotAllowed means the caller may not change the document's links.
var ErrNotAllowed = errors.New("no such document, or you may not change it")

var ticketRE = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,19}-[0-9]{1,9}$`)

// Normalize returns the ticket id in its stored form (upper case) or an error.
func Normalize(id string) (string, error) {
	t := strings.ToUpper(strings.TrimSpace(id))
	if !ticketRE.MatchString(t) {
		return "", fmt.Errorf("%w: %q is not a ticket id like TK-15", ErrInvalid, id)
	}
	return t, nil
}

// DocRef is a document as a hint or a lookup names it.
type DocRef struct {
	DocumentID string `json:"document_id"`
	Title      string `json:"title"`
}

// Hint is a resolved ticket whose decision may not be recorded yet.
type Hint struct {
	Ticket     string    `json:"ticket"`
	Summary    string    `json:"summary"`
	ResolvedAt time.Time `json:"resolved_at"`
	Documents  []DocRef  `json:"documents"`
}

// Service reads and writes links and runs the checker.
type Service struct {
	db      *db.DB
	logger  *slog.Logger
	baseURL string
	token   string
	client  *http.Client
}

// New builds the Service. With an empty baseURL or token the checker is off: links
// still work, hints never appear.
func New(database *db.DB, logger *slog.Logger, baseURL, token, caFile string) (*Service, error) {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("read KS_OUTBOUND_CA_FILE: %w", err)
		}
		pool.AppendCertsFromPEM(pem)
	}
	return &Service{
		db: database, logger: logger, baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"), token: strings.TrimSpace(token),
		client: &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}},
	}, nil
}

// SetClient replaces the HTTP client (tests).
func (s *Service) SetClient(c *http.Client) { s.client = c }

// CheckerOn reports whether the YouTrack checker is configured.
func (s *Service) CheckerOn() bool { return s.baseURL != "" && s.token != "" }

// Link adds and removes ticket links of a document and returns its tickets now.
func (s *Service) Link(ctx context.Context, claimsJSON, docID string, add, remove []string) ([]string, error) {
	norm := func(ids []string) ([]string, error) {
		out := make([]string, 0, len(ids))
		for _, id := range ids {
			t, err := Normalize(id)
			if err != nil {
				return nil, err
			}
			out = append(out, t)
		}
		return out, nil
	}
	addN, err := norm(add)
	if err != nil {
		return nil, err
	}
	removeN, err := norm(remove)
	if err != nil {
		return nil, err
	}
	var out []string
	err = s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var may bool
		if err := tx.QueryRow(ctx, `select knowledge.can_write_document($1::uuid)`, docID).Scan(&may); err != nil {
			return err
		}
		if !may {
			return ErrNotAllowed
		}
		if len(removeN) > 0 {
			if _, err := tx.Exec(ctx, `delete from public.document_tickets where document_id = $1::uuid and ticket = any($2)`, docID, removeN); err != nil {
				return err
			}
		}
		if len(addN) > 0 {
			if _, err := tx.Exec(ctx, `
				insert into public.document_tickets (document_id, ticket)
				select $1::uuid, t from unnest($2::text[]) t
				on conflict do nothing
			`, docID, addN); err != nil {
				return err
			}
		}
		if len(addN)+len(removeN) > 0 {
			detail, _ := json.Marshal(map[string]any{"added": addN, "removed": removeN})
			if _, err := tx.Exec(ctx, `select audit.log_event('document', $1::uuid, 'link_tickets', $2::jsonb)`, docID, detail); err != nil {
				return err
			}
		}
		rows, err := tx.Query(ctx, `select ticket from public.document_tickets where document_id = $1::uuid order by ticket`, docID)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil && strings.Contains(err.Error(), "invalid input syntax for type uuid") {
		return nil, ErrNotAllowed
	}
	return out, err
}

// ForDocument returns a document's tickets (empty when the caller cannot see it).
func (s *Service) ForDocument(ctx context.Context, claimsJSON, docID string) ([]string, error) {
	var out []string
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select ticket from public.document_tickets where document_id = $1::uuid order by ticket`, docID)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	return out, err
}

// DocumentsFor returns the visible documents linked to a ticket.
func (s *Service) DocumentsFor(ctx context.Context, claimsJSON, ticket string) ([]DocRef, error) {
	t, err := Normalize(ticket)
	if err != nil {
		return nil, err
	}
	out := []DocRef{}
	err = s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			select d.id::text, d.title from public.document_tickets dt
			join public.documents d on d.id = dt.document_id
			where dt.ticket = $1 order by d.title
		`, t)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r DocRef
			if err := rows.Scan(&r.DocumentID, &r.Title); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}

// Hints returns the caller's hints, optionally for one ticket project (prefix "TK").
func (s *Service) Hints(ctx context.Context, claimsJSON, prefix string) ([]Hint, error) {
	var p any
	if strings.TrimSpace(prefix) != "" {
		p = strings.TrimSpace(prefix)
	}
	out := []Hint{}
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select ticket, summary, resolved_at, documents from knowledge.ticket_hints($1)`, p)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var h Hint
			var docs []byte
			if err := rows.Scan(&h.Ticket, &h.Summary, &h.ResolvedAt, &docs); err != nil {
				return err
			}
			if err := json.Unmarshal(docs, &h.Documents); err != nil {
				return err
			}
			out = append(out, h)
		}
		return rows.Err()
	})
	return out, err
}

// checkEvery is how often the checker looks at YouTrack.
const checkEvery = 15 * time.Minute

// Run checks the linked tickets until ctx ends; a no-op without configuration.
func (s *Service) Run(ctx context.Context) {
	if !s.CheckerOn() {
		return
	}
	t := time.NewTicker(checkEvery)
	defer t.Stop()
	for {
		if n, err := s.Check(ctx); err != nil && ctx.Err() == nil {
			s.logger.Warn("ticket check failed", "err", err)
		} else if n > 0 {
			s.logger.Info("tickets checked", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Check asks YouTrack about every linked ticket not known as resolved and records the
// answers. It returns how many tickets were checked.
func (s *Service) Check(ctx context.Context) (int, error) {
	if !s.CheckerOn() {
		return 0, nil
	}
	// At most 500 per run, the ones checked longest ago (never checked first), so
	// with more open tickets than that every one still comes round in turn.
	rows, err := s.db.Pool().Query(ctx, `
		select t.ticket from (
		  select distinct dt.ticket from public.document_tickets dt
		) t
		left join knowledge.ticket_state s on s.ticket = t.ticket
		where s.resolved_at is null
		order by s.checked_at nulls first, t.ticket
		limit 500
	`)
	if err != nil {
		return 0, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, err
	}
	for _, id := range ids {
		summary, resolved, cerr := s.fetch(ctx, id)
		var errText *string
		if cerr != nil {
			e := cerr.Error()
			errText = &e
		}
		if _, err := s.db.Pool().Exec(ctx, `
			insert into knowledge.ticket_state (ticket, summary, resolved_at, checked_at, error)
			values ($1, $2, $3, now(), $4)
			on conflict (ticket) do update set
			  summary = case when excluded.error is null then excluded.summary else knowledge.ticket_state.summary end,
			  resolved_at = case when excluded.error is null then excluded.resolved_at else knowledge.ticket_state.resolved_at end,
			  checked_at = now(), error = excluded.error
		`, id, summary, resolved, errText); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}

// fetch asks YouTrack for one ticket's summary and resolution time.
func (s *Service) fetch(ctx context.Context, id string) (string, *time.Time, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.baseURL+"/api/issues/"+url.PathEscape(id)+"?fields=idReadable,summary,resolved", nil)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("Accept", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return "", nil, fmt.Errorf("youtrack: %s", strings.ReplaceAll(err.Error(), s.token, "[token]"))
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("youtrack answered %d for %s", resp.StatusCode, id)
	}
	var issue struct {
		Summary  string `json:"summary"`
		Resolved *int64 `json:"resolved"`
	}
	if err := json.Unmarshal(body, &issue); err != nil {
		return "", nil, fmt.Errorf("youtrack answer for %s unreadable", id)
	}
	if issue.Resolved == nil {
		return issue.Summary, nil, nil
	}
	t := time.UnixMilli(*issue.Resolved)
	return issue.Summary, &t, nil
}
