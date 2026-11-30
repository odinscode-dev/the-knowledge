package rlstest

import "testing"

// the query side of the full-text arm drops stop words (German, English,
// Spanish lists); the stored text is untouched.
func TestSearchTsquery_StopWords(t *testing.T) {
	requireDB(t)
	cases := []struct {
		query string
		want  string // "" = NULL (no full-text arm)
	}{
		{"die Pflanze", "'pflanze'"},
		{"Die", ""},
		{"the and der die das", ""},
		{"", ""},
		{"Wasser im Substrat", "'substrat' & 'wasser'"},
		{"\"die Pflanze\"", "'pflanze'"},
		{"Pflanze -die", "'pflanze'"},
		{"Pflanze or die", "'pflanze'"},
		{"Zebrafink", "'zebrafink'"},
	}
	for _, c := range cases {
		var got *string
		if err := adminDB.Pool().QueryRow(ctx(), `select knowledge.search_tsquery($1)::text`, c.query).Scan(&got); err != nil {
			t.Fatalf("search_tsquery(%q): %v", c.query, err)
		}
		switch {
		case c.want == "" && got != nil:
			t.Errorf("search_tsquery(%q) = %q, want NULL", c.query, *got)
		case c.want != "" && (got == nil || *got != c.want):
			t.Errorf("search_tsquery(%q) = %v, want %q", c.query, deref(got), c.want)
		}
	}
}

func TestSearchTsquery_NotCallableByUsers(t *testing.T) {
	requireDB(t)
	for _, role := range []string{"authenticated", "anon"} {
		var ok bool
		if err := adminDB.Pool().QueryRow(ctx(),
			`select has_function_privilege($1, 'knowledge.search_tsquery(text)', 'execute')`, role).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		if ok {
			t.Errorf("%s may execute knowledge.search_tsquery", role)
		}
	}
}

func deref(s *string) string {
	if s == nil {
		return "NULL"
	}
	return *s
}
