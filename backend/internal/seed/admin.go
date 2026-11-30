package seed

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/config"
	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/gotrue"
)

// bootstrapLoginDomain must match httpapi/login.go's loginDomain. Duplicated
// rather than imported: seed is a lower-level package (main wires it up
// before/independently of the HTTP layer) and must not depend on httpapi.
var bootstrapLoginDomain = config.DefaultLoginDomain

// SetLoginDomain sets the domain of the bootstrap admin's login address; it must
// be the one the HTTP API uses (KS_LOGIN_DOMAIN).
func SetLoginDomain(d string) {
	if d != "" {
		bootstrapLoginDomain = d
	}
}

// Admin creates the very first admin account on a completely fresh
// deployment, if KS_BOOTSTRAP_ADMIN_LOGIN/_PASSWORD are set and no admin
// exists yet. Without this, nobody could ever create the first admin: every
// other path into public.profiles requires an existing admin caller
// (internal/httpapi/admin_users.go, the profiles_insert_admin RLS policy) —
// a chicken-and-egg problem on a fresh, empty database.
//
// Idempotent and never fails startup, same contract as AgentGuide/UserGuide:
// a no-op once any admin exists. Runs the profile insert directly on the
// pool (the superuser connection, bypassing RLS) — there is by definition no
// authenticated principal yet to run it as.
func Admin(ctx context.Context, database *db.DB, gt *gotrue.Client, jwtSecret, jwtIssuer, login, password string, logger *slog.Logger) error {
	if login == "" || password == "" {
		return nil
	}

	var anyAdmin bool
	if err := database.Pool().QueryRow(ctx,
		`select exists (select 1 from public.profiles where role = 'admin')`,
	).Scan(&anyAdmin); err != nil {
		return fmt.Errorf("check for existing admin: %w", err)
	}
	if anyAdmin {
		return nil
	}

	login = strings.ToLower(strings.TrimSpace(login))
	email := login + "@" + bootstrapLoginDomain

	serviceToken, err := auth.MintServiceRoleToken(jwtSecret, jwtIssuer)
	if err != nil {
		return fmt.Errorf("mint service_role token: %w", err)
	}

	userID, err := gt.AdminCreateUser(ctx, serviceToken, email, password)
	if errors.Is(err, gotrue.ErrUserExists) {
		// A GoTrue user with this email exists (e.g. a prior run created it
		// and then crashed before the profile insert below) but no admin
		// profile yet. Nothing safe to do automatically — which password is
		// it now? Leave it for a human rather than guess.
		logger.Warn("bootstrap admin: gotrue user already exists but no admin profile — needs a manual fix", "email", email)
		return nil
	}
	if err != nil {
		return fmt.Errorf("gotrue admin create: %w", err)
	}

	if _, err := database.Pool().Exec(ctx, `
		insert into public.profiles (user_id, email, display_name, role, must_change_password)
		values ($1::uuid, $2, 'Admin', 'admin', true)
	`, userID, email); err != nil {
		return fmt.Errorf("insert bootstrap admin profile (gotrue user %s already created): %w", userID, err)
	}

	logger.Info("bootstrap admin created — must_change_password is set, so this is a one-time password", "login", login, "user_id", userID)
	return nil
}

// DetectLoginDomain returns the domain the existing accounts' login addresses use
// (the most common one), or "" when there is no account yet. It lets an
// installation from before KS_LOGIN_DOMAIN existed keep working without setting it.
func DetectLoginDomain(ctx context.Context, database *db.DB) (string, error) {
	var d string
	err := database.Pool().QueryRow(ctx, `
		select split_part(email, '@', 2) from public.profiles
		where email like '%@%' group by 1 order by count(*) desc, 1 limit 1`).Scan(&d)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return d, err
}
