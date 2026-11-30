package rlstest

import (
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/httpapi"
)

// logEventAs calls audit.log_event inside the caller's RLS context, exactly as
// the ingest and department write paths do, with the given JWT claims.
func logEventAs(t *testing.T, claimsJSON, target string) {
	t.Helper()
	if err := testDB.WithUser(ctx(), claimsJSON, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx(),
			`select audit.log_event('document', gen_random_uuid(), 'create', jsonb_build_object('title', $1::text))`, target)
		return err
	}); err != nil {
		t.Fatalf("log_event: %v", err)
	}
}

type auditOrigin struct {
	channel, tokenID, tokenLabel string
}

func originOf(t *testing.T, target string) auditOrigin {
	t.Helper()
	var o auditOrigin
	if err := adminDB.Pool().QueryRow(ctx(), `
		select coalesce(channel, 'NULL'), coalesce(token_id::text, ''), coalesce(token_label, 'NULL')
		from audit.event where detail->>'title' = $1`, target,
	).Scan(&o.channel, &o.tokenID, &o.tokenLabel); err != nil {
		t.Fatalf("read audit row %q: %v", target, err)
	}
	return o
}

// TestAuditOrigin: a web session is recorded as 'web', a PAT request as 'api'
// with the token's label snapshot (surviving the token's deletion), and
// server bootstrap work as 'system' (migration 0026).
func TestAuditOrigin(t *testing.T) {
	requireDB(t)
	u := newUser(t, "supervisor")

	logEventAs(t, claims(u), "via-web")
	if o := originOf(t, "via-web"); o.channel != "web" || o.tokenID != "" {
		t.Errorf("web session: %+v", o)
	}

	var tokenID string
	if err := adminDB.Pool().QueryRow(ctx(),
		`insert into auth_admin.mcp_tokens (token_hash, supabase_user_id, label)
		 values ('h-'||gen_random_uuid()::text, $1::uuid, 'Claude Desktop') returning id::text`, u,
	).Scan(&tokenID); err != nil {
		t.Fatalf("insert token: %v", err)
	}
	apiClaims := fmt.Sprintf(`{"sub":%q,"role":"authenticated","ks_token_id":%q}`, u, tokenID)
	logEventAs(t, apiClaims, "via-api")
	if o := originOf(t, "via-api"); o.channel != "api" || o.tokenID != tokenID || o.tokenLabel != "Claude Desktop" {
		t.Errorf("api token: %+v", o)
	}

	if _, err := adminDB.Pool().Exec(ctx(), `delete from auth_admin.mcp_tokens where id = $1::uuid`, tokenID); err != nil {
		t.Fatalf("delete token: %v", err)
	}
	if o := originOf(t, "via-api"); o.tokenLabel != "Claude Desktop" || o.tokenID != tokenID {
		t.Errorf("the snapshot must outlive the token: %+v", o)
	}

	systemClaims := fmt.Sprintf(`{"sub":%q,"role":"authenticated","ks_channel":"system"}`, u)
	logEventAs(t, systemClaims, "via-system")
	if o := originOf(t, "via-system"); o.channel != "system" {
		t.Errorf("system: %+v", o)
	}
}

// TestAuditActorRole: log_event snapshots the actor's account type (0028), and
// the read expression falls back to the person's current role for rows written
// before the snapshot existed.
func TestAuditActorRole(t *testing.T) {
	requireDB(t)
	admin := newUser(t, "admin")
	logEventAs(t, claims(admin), "role-new")

	role := func(target string) string {
		t.Helper()
		var got string
		if err := adminDB.Pool().QueryRow(ctx(),
			`select `+httpapi.AuditActorRoleSQL+` from audit.event where detail->>'title' = $1`, target,
		).Scan(&got); err != nil {
			t.Fatalf("read role for %q: %v", target, err)
		}
		return got
	}
	if got := role("role-new"); got != "admin" {
		t.Errorf("snapshot role = %q, want admin", got)
	}

	// A pre-0028 row: no snapshot, so the current role is shown.
	if _, err := adminDB.Pool().Exec(ctx(), `update audit.event set actor_role = null where detail->>'title' = 'role-new'`); err != nil {
		t.Fatal(err)
	}
	if got := role("role-new"); got != "admin" {
		t.Errorf("fallback to the current role = %q, want admin", got)
	}

	// The snapshot wins over a later role change.
	if _, err := adminDB.Pool().Exec(ctx(), `update audit.event set actor_role = 'user2' where detail->>'title' = 'role-new'`); err != nil {
		t.Fatal(err)
	}
	if got := role("role-new"); got != "user2" {
		t.Errorf("snapshot must win over the current role, got %q", got)
	}
}
