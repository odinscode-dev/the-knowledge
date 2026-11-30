package httpapi

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// auditEvent records one write through the SECURITY DEFINER function
// audit.log_event, inside the operation's own transaction so both commit or
// roll back together (strict: a compliance log may not have gaps). The actor
// comes from the transaction's JWT claims, never from here. targetID may be
// empty for events without a row of their own (the settings). Detail must
// never carry a password or token value.
func auditEvent(ctx context.Context, tx pgx.Tx, targetType, targetID, action string, detail map[string]any) error {
	raw := []byte("{}")
	if detail != nil {
		marshaled, err := json.Marshal(detail)
		if err != nil {
			return fmt.Errorf("marshal audit detail: %w", err)
		}
		raw = marshaled
	}
	if _, err := tx.Exec(ctx,
		`select audit.log_event($1, nullif($2, '')::uuid, $3, $4::jsonb)`,
		targetType, targetID, action, raw,
	); err != nil {
		return fmt.Errorf("write audit event: %w", err)
	}
	return nil
}

// auditEventAs is auditEvent for a transaction on the privileged pool (the
// token and backup tables admit no other role): the caller's claims are set
// by hand, as WithUser does.
func auditEventAs(ctx context.Context, tx pgx.Tx, claimsJSON, targetType, targetID, action string, detail map[string]any) error {
	if _, err := tx.Exec(ctx, "select set_config('request.jwt.claims', $1, true)", claimsJSON); err != nil {
		return err
	}
	return auditEvent(ctx, tx, targetType, targetID, action, detail)
}

// poolTx runs fn in a transaction on the privileged pool and commits it, or
// rolls it back when fn fails — for the tables (tokens, backup target) that
// admit no role but the app's own.
func poolTx(ctx context.Context, pool interface {
	Begin(context.Context) (pgx.Tx, error)
}, fn func(tx pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
