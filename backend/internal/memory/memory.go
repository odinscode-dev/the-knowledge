// Package memory is the private working memory of agents (migration 0056):
// short notes per project ("we decided X", "open thread: Y") that an agent writes
// without asking the user and reads back in its next session. It is deliberately
// not a document store: no chunks, no embedding, no graph, no departments, no
// approval, no audit. Each entry belongs to the account that wrote it and only that
// account sees it — the database enforces this (RLS on memory.entry), so every call
// here runs through db.WithUser with the caller's claims and filters on nothing
// itself.
package memory

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/searchstats"
)

// Limits. MaxEntries, MaxTextChars, MaxProjectChars and MaxTags mirror the checks in
// migration 0056; they are checked here first so the agent gets a sentence instead
// of a constraint name.
const (
	MaxEntries      = 2000
	MaxTextChars    = 4000
	MaxProjectChars = 100
	MaxTags         = 10
	MaxTagChars     = 50

	DefaultTTLDays = 30
	MaxTTLDays     = 3650

	DefaultRecallLimit = 20
	MaxRecallLimit     = 100
	DefaultListLimit   = 100
	MaxListLimit       = 500

	// purgeBatch bounds one call of memory.purge_expired.
	purgeBatch = 1000
)

var (
	// ErrNotFound: no such entry, or not the caller's (deliberately not told apart).
	ErrNotFound = errors.New("no such memory entry, or it is not yours (or it expired)")
	// ErrFull: the account holds MaxEntries live entries.
	ErrFull = fmt.Errorf("memory full: at most %d entries per account — forget entries you no longer need, or promote lasting ones to documents", MaxEntries)
	// ErrInvalid wraps a caller mistake; the text says what to change.
	ErrInvalid = errors.New("invalid memory argument")
)

// Entry is one note as the caller sees it.
type Entry struct {
	ID             string     `json:"id"`
	Project        string     `json:"project"`
	Text           string     `json:"text"`
	Tags           []string   `json:"tags"`
	CreatedAt      time.Time  `json:"created_at"`
	LastRecalledAt *time.Time `json:"last_recalled_at,omitempty"`
	ExpiresAt      time.Time  `json:"expires_at"`
}

// Service reads and writes memory entries.
type Service struct {
	db      *db.DB
	ttlDays int
	logger  *slog.Logger
}

// New builds the service. ttlDays is how long an entry lives after it was written
// or last recalled (KS_MEMORY_TTL_DAYS); out of range falls back to DefaultTTLDays.
func New(database *db.DB, ttlDays int, logger *slog.Logger) *Service {
	if ttlDays < 1 || ttlDays > MaxTTLDays {
		if logger != nil {
			logger.Warn("KS_MEMORY_TTL_DAYS out of range, using the default", "value", ttlDays, "default", DefaultTTLDays)
		}
		ttlDays = DefaultTTLDays
	}
	return &Service{db: database, ttlDays: ttlDays, logger: logger}
}

// TTLDays is the configured lifetime of an entry.
func (s *Service) TTLDays() int { return s.ttlDays }

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// normalizeProject trims the key. It is matched ignoring case, kept as written.
func normalizeProject(project string) (string, error) {
	p := strings.TrimSpace(project)
	if p == "" {
		return "", invalid("project is required (a short key such as the ticket prefix or repository name)")
	}
	if utf8.RuneCountInString(p) > MaxProjectChars {
		return "", invalid("project is longer than %d characters", MaxProjectChars)
	}
	return p, nil
}

// normalizeTags trims, drops empty and repeated tags (ignoring case) and masks
// secrets in them.
func normalizeTags(tags []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range tags {
		t = strings.TrimSpace(searchstats.MaskSecrets(t))
		if t == "" || seen[strings.ToLower(t)] {
			continue
		}
		if utf8.RuneCountInString(t) > MaxTagChars {
			return nil, invalid("a tag is longer than %d characters", MaxTagChars)
		}
		seen[strings.ToLower(t)] = true
		out = append(out, t)
	}
	if len(out) > MaxTags {
		return nil, invalid("at most %d tags", MaxTags)
	}
	return out, nil
}

// Remember stores one note. Secrets in it are masked before anything is written
// (the same masking as the search log for the gaps analysis): an agent may paste a
// command line with a token, and what is never stored cannot leak. No embedding is
// computed: the write is a single insert.
func (s *Service) Remember(ctx context.Context, claimsJSON, project, text string, tags []string) (Entry, error) {
	p, err := normalizeProject(project)
	if err != nil {
		return Entry{}, err
	}
	p = searchstats.MaskSecrets(p)
	if strings.TrimSpace(text) == "" {
		return Entry{}, invalid("text is required")
	}
	if utf8.RuneCountInString(text) > MaxTextChars {
		return Entry{}, invalid("text is longer than %d characters — keep a note short, or write a document with add_knowledge", MaxTextChars)
	}
	masked := strings.TrimSpace(searchstats.MaskSecrets(text))
	if utf8.RuneCountInString(masked) > MaxTextChars {
		// Masking replaces a short secret with a longer marker; only possible at the edge.
		return Entry{}, invalid("text is longer than %d characters after masking secrets", MaxTextChars)
	}
	tg, err := normalizeTags(tags)
	if err != nil {
		return Entry{}, err
	}

	var e Entry
	err = s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		return scanEntry(tx.QueryRow(ctx, `insert into memory.entry (project, text, tags, expires_at)
			values ($1, $2, $3, now() + make_interval(days => $4))
			returning id::text, project, text, tags, created_at, last_recalled_at, expires_at`,
			p, masked, tg, s.ttlDays), &e)
	})
	if err != nil {
		return Entry{}, mapError(err)
	}
	return e, nil
}

// Recall returns the caller's entries of a project: with a query the best matches
// first (full text, any word, prefixes; weighed down by age), without one the newest
// first. Every returned entry's expiry moves to at least now + TTL — what is used
// stays. A query of only common words lists the newest.
func (s *Service) Recall(ctx context.Context, claimsJSON, project, query string, limit int) ([]Entry, error) {
	p, err := normalizeProject(project)
	if err != nil {
		return nil, err
	}
	limit = clamp(limit, DefaultRecallLimit, MaxRecallLimit)
	var out []Entry
	err = s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			select e.id::text, e.project, e.text, e.tags, e.created_at, e.last_recalled_at, e.expires_at
			from memory.entry e, (select memory.recall_tsquery($2) as q) p
			where lower(e.project) = lower($1)
			  and (p.q is null or e.fts @@ p.q)
			order by case when p.q is null then 0
			              else ts_rank(e.fts, p.q)
			                   / (1 + extract(epoch from now() - e.created_at) / 86400 / 30)
			         end desc,
			         e.created_at desc, e.id
			limit $3`, p, query, limit)
		if err != nil {
			return err
		}
		out, err = collect(rows)
		if err != nil || len(out) == 0 {
			return err
		}
		ids := make([]string, len(out))
		for i, e := range out {
			ids[i] = e.ID
		}
		// Extend in the same transaction: a recall that answered also kept its answer.
		ext, err := tx.Query(ctx, `update memory.entry
			set expires_at = greatest(expires_at, now() + make_interval(days => $2)),
			    last_recalled_at = now()
			where id = any ($1::uuid[])
			returning id::text, expires_at, last_recalled_at`, ids, s.ttlDays)
		if err != nil {
			return err
		}
		defer ext.Close()
		byID := map[string]int{}
		for i, e := range out {
			byID[e.ID] = i
		}
		for ext.Next() {
			var id string
			var exp time.Time
			var rec *time.Time
			if err := ext.Scan(&id, &exp, &rec); err != nil {
				return err
			}
			if i, ok := byID[id]; ok {
				out[i].ExpiresAt, out[i].LastRecalledAt = exp, rec
			}
		}
		return ext.Err()
	})
	if err != nil {
		return nil, mapError(err)
	}
	return out, nil
}

// Get returns one of the caller's entries without extending it.
func (s *Service) Get(ctx context.Context, claimsJSON, id string) (Entry, error) {
	var e Entry
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		return scanEntry(tx.QueryRow(ctx, `select id::text, project, text, tags, created_at, last_recalled_at, expires_at
			from memory.entry where id = $1::uuid`, id), &e)
	})
	if err != nil {
		return Entry{}, mapError(err)
	}
	return e, nil
}

// Forget deletes one of the caller's entries for good.
func (s *Service) Forget(ctx context.Context, claimsJSON, id string) error {
	var n int64
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `delete from memory.entry where id = $1::uuid and expires_at > now()`, id)
		n = tag.RowsAffected()
		return err
	})
	if err != nil {
		return mapError(err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// List returns the caller's entries, newest first, of one project or of all
// ("" = all), and how many there are in total. It does not extend anything.
func (s *Service) List(ctx context.Context, claimsJSON, project string, limit int) ([]Entry, int, error) {
	project = strings.TrimSpace(project)
	limit = clamp(limit, DefaultListLimit, MaxListLimit)
	var (
		out   []Entry
		total int
	)
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `select count(*)::int from memory.entry
			where $1 = '' or lower(project) = lower($1)`, project).Scan(&total); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `select id::text, project, text, tags, created_at, last_recalled_at, expires_at
			from memory.entry
			where $1 = '' or lower(project) = lower($1)
			order by created_at desc, id
			limit $2`, project, limit)
		if err != nil {
			return err
		}
		out, err = collect(rows)
		return err
	})
	if err != nil {
		return nil, 0, mapError(err)
	}
	return out, total, nil
}

// PurgeExpired removes expired entries on the backend's own connection (ks_app may
// only call memory.purge_expired) and returns how many went. It logs and carries on
// rather than failing: the next run retries.
func (s *Service) PurgeExpired(ctx context.Context) int {
	var n int
	if err := s.db.Pool().QueryRow(ctx, `select memory.purge_expired($1)`, purgeBatch).Scan(&n); err != nil {
		s.logger.Error("purge expired memory failed", "err", err)
		return 0
	}
	return n
}

// RunRetention removes expired entries once at start and then every hour, until ctx
// ends — the same rhythm as the trash retention. Expired entries are invisible to
// their owner the moment they expire (the read policy checks expires_at); this only
// frees the space.
func (s *Service) RunRetention(ctx context.Context) {
	run := func() {
		defer func() {
			if r := recover(); r != nil {
				s.logger.Error("memory retention run panicked", "panic", r)
			}
		}()
		for {
			n := s.PurgeExpired(ctx)
			if n > 0 {
				s.logger.Info("memory: removed expired entries", "count", n)
			}
			if n < purgeBatch {
				return
			}
		}
	}
	run()
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			run()
		}
	}
}

func clamp(n, def, max int) int {
	if n <= 0 {
		return def
	}
	if n > max {
		return max
	}
	return n
}

func scanEntry(row pgx.Row, e *Entry) error {
	return row.Scan(&e.ID, &e.Project, &e.Text, &e.Tags, &e.CreatedAt, &e.LastRecalledAt, &e.ExpiresAt)
}

func collect(rows pgx.Rows) ([]Entry, error) {
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		var e Entry
		if err := scanEntry(rows, &e); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// mapError turns the database's answers into the package's errors.
func mapError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "54000" {
		return ErrFull
	}
	return err
}
