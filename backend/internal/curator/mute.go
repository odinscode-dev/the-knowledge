package curator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Mute limits: the reason is said in a sentence, and a mute ends within a year, so an accepted
// finding is looked at again rather than hidden for good.
const (
	MaxMuteReason = 500
	MaxMuteDays   = 366
)

// The refusals of Mute, for the callers to word.
var (
	ErrMuteKind   = errors.New("unknown kind")
	ErrMuteReason = errors.New("a reason of 1 to 500 characters is required")
	ErrMuteUntil  = errors.New("the mute must end in the future and within a year")
	ErrNoDocument = errors.New("no such document")
	ErrNoMute     = errors.New("no such mute")
)

// MuteInfo is a mute in force.
type MuteInfo struct {
	Kind        Kind      `json:"kind"`
	DocumentID  string    `json:"document_id"`
	Reason      string    `json:"reason"`
	Until       time.Time `json:"until"`
	MutedByName string    `json:"muted_by_name"`
	CreatedAt   time.Time `json:"created_at"`
}

// MuteRequest is what an admin decides: this finding is accepted, for this reason, until then.
type MuteRequest struct {
	Kind       Kind
	DocumentID string
	Reason     string
	Until      time.Time
}

// Validate checks the request as a person enters it and returns it with the reason trimmed.
func (m MuteRequest) Validate(now time.Time) (MuteRequest, error) {
	if _, ok := SeverityOf(m.Kind); !ok {
		return m, ErrMuteKind
	}
	m.Reason = strings.TrimSpace(m.Reason)
	if n := len([]rune(m.Reason)); n == 0 || n > MaxMuteReason {
		return m, ErrMuteReason
	}
	if !m.Until.After(now) || m.Until.After(now.AddDate(0, 0, MaxMuteDays)) {
		return m, ErrMuteUntil
	}
	return m, nil
}

// MuteIn stores a mute in tx, replacing one for the same finding, and names the admin who
// decided. The caller validates the request, checks that the caller is an admin and writes the
// audit event in the same transaction.
func MuteIn(ctx context.Context, tx pgx.Tx, m MuteRequest, byUserID string) error {
	tag, err := tx.Exec(ctx, `
		insert into curator.mute (kind, document_id, reason, until, muted_by, muted_by_name)
		select $1, d.id, $3, $4, $5::uuid,
		       (select coalesce(nullif(p.display_name, ''), p.email) from public.profiles p where p.user_id = $5::uuid)
		from public.documents d
		where d.id = $2::uuid
		on conflict (kind, document_id) do update set
		  reason = excluded.reason, until = excluded.until, muted_by = excluded.muted_by,
		  muted_by_name = excluded.muted_by_name, created_at = now()
	`, string(m.Kind), m.DocumentID, m.Reason, m.Until, byUserID)
	if err != nil {
		return fmt.Errorf("store mute: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNoDocument
	}
	return nil
}

// UnmuteIn removes a mute in tx and returns what it held, for the audit event.
func UnmuteIn(ctx context.Context, tx pgx.Tx, kind Kind, documentID string) (MuteInfo, error) {
	var m MuteInfo
	var k string
	var by *string
	err := tx.QueryRow(ctx, `
		delete from curator.mute where kind = $1 and document_id = $2::uuid
		returning kind, document_id::text, reason, until, muted_by_name, created_at
	`, string(kind), documentID).Scan(&k, &m.DocumentID, &m.Reason, &m.Until, &by, &m.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, ErrNoMute
	}
	if err != nil {
		return m, fmt.Errorf("remove mute: %w", err)
	}
	m.Kind = Kind(k)
	if by != nil {
		m.MutedByName = *by
	}
	return m, nil
}

func activeMutes(ctx context.Context, tx pgx.Tx) ([]MuteInfo, error) {
	rows, err := tx.Query(ctx, `
		select kind, document_id::text, reason, until, coalesce(muted_by_name, ''), created_at
		from curator.mute
		where until > now()
		order by created_at desc
	`)
	if err != nil {
		return nil, fmt.Errorf("read mutes: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (MuteInfo, error) {
		var m MuteInfo
		var k string
		err := row.Scan(&k, &m.DocumentID, &m.Reason, &m.Until, &m.MutedByName, &m.CreatedAt)
		m.Kind = Kind(k)
		return m, err
	})
	if err != nil {
		return nil, fmt.Errorf("read mutes: %w", err)
	}
	return out, nil
}
