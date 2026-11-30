package config

import (
	"net/url"
	"os"
)

// The public demo values that .env.example of Supabase's self-hosting setup, and
// so of this repository, used to ship with. They are published, so a
// deployment that still runs on them has no secrets at all: anyone can sign a
// login (JWT_SECRET) or open the database (POSTGRES_PASSWORD). scripts/install.sh
// replaces them on a fresh install; this is the net under every other way to
// start.
const (
	demoJWTSecret        = "your-super-secret-jwt-token-with-at-least-32-characters-long"
	demoPostgresPassword = "your-super-secret-and-long-postgres-password"
)

// AllowDemoSecrets reports whether the operator chose, with KS_ALLOW_DEMO_SECRETS=true,
// to run on the public demo values anyway: for a throwaway development setup only.
func AllowDemoSecrets() bool { return os.Getenv("KS_ALLOW_DEMO_SECRETS") == "true" }

// DemoSecretProblems names the settings that still hold a public demo value.
// The names only, never the values.
func (c Config) DemoSecretProblems() []string {
	var problems []string
	if c.JWTSecret == demoJWTSecret {
		problems = append(problems, "JWT_SECRET")
	}
	for _, raw := range []struct{ name, url string }{
		{"KS_DATABASE_URL", c.DatabaseURL},
		{"KS_GRAPH_OWNER_DATABASE_URL", c.GraphOwnerDatabaseURL},
	} {
		if u, err := url.Parse(raw.url); err == nil && u.User != nil {
			if pw, _ := u.User.Password(); pw == demoPostgresPassword {
				problems = append(problems, raw.name+" (POSTGRES_PASSWORD)")
			}
		}
	}
	return problems
}
