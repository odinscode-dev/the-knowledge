package migrate

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io/fs"
	"sort"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/odinscode-dev/the-knowledge/migrations"
)

// AppRole is the database login the running server uses (migration 0034).
const AppRole = "ks_app"

// MinAppPasswordLen is the shortest password SetAppRolePassword accepts. The
// role can be reached over the network, so this is not a place for a short one.
const MinAppPasswordLen = 24

// scramIterations is PostgreSQL's own default for SCRAM-SHA-256 verifiers.
const scramIterations = 4096

// SetAppRolePassword gives ks_app its login password. Migration 0034 creates
// the role without one because a password does not belong in a migration file;
// this runs after the migrations, with the connection that applied them.
//
// The server is sent a SCRAM-SHA-256 verifier, not the password: a statement
// with the plain text would show up in the server log and in pg_stat_activity.
func SetAppRolePassword(ctx context.Context, pool *pgxpool.Pool, password string) error {
	if err := validateAppPassword(password); err != nil {
		return err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return fmt.Errorf("salt: %w", err)
	}
	verifier, err := scramVerifier(password, salt, scramIterations)
	if err != nil {
		return err
	}
	// The verifier is base64 plus "$", ":" and "-": nothing that needs quoting.
	if _, err := pool.Exec(ctx, "alter role "+AppRole+" password '"+verifier+"'"); err != nil {
		return fmt.Errorf("set the password of %s: %w", AppRole, err)
	}
	return nil
}

// validateAppPassword accepts printable ASCII only, so the SCRAM key derivation
// (RFC 7677 runs SASLprep over the password) is the identity and both sides
// derive the same keys, and it rules out a quote or backslash that a connection
// URL would have to escape.
func validateAppPassword(password string) error {
	return validateRolePassword("KS_APP_DB_PASSWORD", password)
}

// validateRolePassword is validateAppPassword for any role; name is the
// variable the password came from, for the messages.
func validateRolePassword(name, password string) error {
	if len(password) < MinAppPasswordLen {
		return fmt.Errorf("%s must be at least %d characters (openssl rand -hex 24)", name, MinAppPasswordLen)
	}
	for _, r := range password {
		switch {
		case r < 0x21 || r > 0x7e:
			return fmt.Errorf("%s may only contain printable ASCII without spaces", name)
		case r == '\'' || r == '\\' || r == '@' || r == ':' || r == '/' || r == '?' || r == '#' || r == '%':
			return fmt.Errorf("%s may not contain ' \\ @ : / ? # %% — it goes into a connection URL (use letters and digits, e.g. openssl rand -hex 24)", name)
		}
	}
	return nil
}

// scramVerifier builds the value PostgreSQL stores for a SCRAM-SHA-256 login:
// SCRAM-SHA-256$<iterations>:<salt>$<StoredKey>:<ServerKey>, RFC 5802.
func scramVerifier(password string, salt []byte, iterations int) (string, error) {
	salted, err := pbkdf2.Key(sha256.New, password, salt, iterations, sha256.Size)
	if err != nil {
		return "", fmt.Errorf("derive key: %w", err)
	}
	clientKey := hmacSHA256(salted, "Client Key")
	storedKey := sha256.Sum256(clientKey)
	serverKey := hmacSHA256(salted, "Server Key")
	enc := base64.StdEncoding
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s",
		iterations, enc.EncodeToString(salt), enc.EncodeToString(storedKey[:]), enc.EncodeToString(serverKey)), nil
}

func hmacSHA256(key []byte, msg string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(msg))
	return m.Sum(nil)
}

// Pending returns the embedded migrations that are not recorded in
// public.schema_migrations yet. The running server uses it to refuse to start
// against a schema the migrate step has not brought up to date.
func Pending(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	rows, err := pool.Query(ctx, "select version from public.schema_migrations")
	if err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}
	defer rows.Close()
	applied := make(map[string]bool)
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, fmt.Errorf("scan schema_migrations row: %w", err)
		}
		applied[v] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}

	entries, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		return nil, fmt.Errorf("list embedded migrations: %w", err)
	}
	sort.Strings(entries)
	var pending []string
	for _, name := range entries {
		if !applied[name] {
			pending = append(pending, name)
		}
	}
	return pending, nil
}
