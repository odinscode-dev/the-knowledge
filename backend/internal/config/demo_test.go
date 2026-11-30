package config

import (
	"reflect"
	"testing"
)

func TestDemoSecretProblems(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
		want []string
	}{
		{"real secrets", Config{JWTSecret: "x7Gq...real", DatabaseURL: "postgres://ks_app:pw@db/postgres"}, nil},
		{"demo jwt", Config{JWTSecret: demoJWTSecret}, []string{"JWT_SECRET"}},
		{"demo database password", Config{JWTSecret: "real", DatabaseURL: "postgres://postgres:" + demoPostgresPassword + "@db:5432/postgres?sslmode=disable"}, []string{"KS_DATABASE_URL (POSTGRES_PASSWORD)"}},
		{"both", Config{JWTSecret: demoJWTSecret, DatabaseURL: "postgres://postgres:" + demoPostgresPassword + "@db/postgres"}, []string{"JWT_SECRET", "KS_DATABASE_URL (POSTGRES_PASSWORD)"}},
		{"empty", Config{}, nil},
	}
	for _, tc := range tests {
		if got := tc.cfg.DemoSecretProblems(); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestAllowDemoSecrets(t *testing.T) {
	t.Setenv("KS_ALLOW_DEMO_SECRETS", "")
	if AllowDemoSecrets() {
		t.Error("demo secrets must be refused unless asked for")
	}
	t.Setenv("KS_ALLOW_DEMO_SECRETS", "true")
	if !AllowDemoSecrets() {
		t.Error("KS_ALLOW_DEMO_SECRETS=true must allow them")
	}
}
