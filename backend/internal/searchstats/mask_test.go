package searchstats

import (
	"strings"
	"testing"
)

// The secrets below are made up; they only have the shape of real ones.
func TestMaskSecrets_MasksValues(t *testing.T) {
	cases := map[string]string{
		"pat ks_Fake0Fake1Fake2Fake3Fake4Fake5Fake6Fake7 geht nicht": "pat [masked] geht nicht",
		"uk1_Fake0Fake1Fake2Fake3Fake4_5":                            "[masked]",
		"key sk-ant-api03-FakeFakeFakeFake0123":                      "key [masked]",
		"ghp_fakefakefakefakefakefake0123456789":                     "[masked]",
		"AKIAFAKEFAKEFAKE0123":                                       "[masked]",
		"eyJmYWtlIjoiZmFrZSJ9.eyJmYWtlIjoiZmFrZSJ9.ZmFrZWZha2VmYWtl": "[masked]",
		"-----BEGIN OPENSSH PRIVATE KEY----- b3BlbnNzaC1r":           "[masked] b3BlbnNzaC1r",
		"redmine 0123456789abcdef0123456789abcdef01234567":           "redmine [masked]",
		"password: hunter2":                                          "password: [masked]",
		"token=abc":                                                  "token=[masked]",
		"mqtt passwort Fake0Pass!":                                   "mqtt passwort [masked]",
		"api_key 'x y'":                                              "api_key [masked]",
		"postgres://app:fake0pass@db:5432/knowledge":                 "postgres://app:[masked]@db:5432/knowledge",
		"Bearer fakeFAKE1234567890fakeFAKE0987654321":                "Bearer [masked]",
	}
	for in, want := range cases {
		if got := MaskSecrets(in); got != want {
			t.Errorf("MaskSecrets(%q) = %q, want %q", in, got, want)
		}
	}
}

// Questions as people ask them keep every word, ids included.
func TestMaskSecrets_KeepsQuestions(t *testing.T) {
	for _, q := range []string{
		"telegram bot benachrichtigung token chat-id",
		"shop api anmeldung rechte rollen middleware sitzung passwort",
		"carbide ui design tokens farben dark light mode",
		"mqtt zugangsdaten benutzer passwort broker wo abrufen",
		"matomo stats.example.com matomo-token",
		"bfb761f2-2fa0-48c1-9c5c-383ae21f3eaa",
		"audit-log-mit-schattenquery-bei-jeder-suche schattenabfrage",
		"wiki://knowledge/decision/wissen-bekommt-zeitliche-g-ltigkeit",
		"rollout-2026-10-12 ergebnisse",
		"/opt/knowledge/backend/internal/searchstats/searchstats.go",
		"Kurator Korpus-Audit a064dc6",
		"wo liegt das token?",
		"Donaudampfschifffahrtsgesellschaftskapitän",
	} {
		if got := MaskSecrets(q); got != q {
			t.Errorf("MaskSecrets(%q) = %q, want it unchanged", q, got)
		}
	}
}

func TestNormalizeTerm_MasksBeforeCutting(t *testing.T) {
	// The key sits across the length limit: masked first, it is never stored in part.
	q := strings.Repeat("wort ", 22) + "ks_Fake0Fake1Fake2Fake3Fake4Fake5Fake6Fake7"
	got := NormalizeTerm(q)
	if strings.Contains(got, "fake") || !strings.HasSuffix(got, "[masked]") {
		t.Errorf("NormalizeTerm = %q, want the key masked as a whole", got)
	}
}
