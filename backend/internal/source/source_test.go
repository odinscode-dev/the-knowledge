package source

import "testing"

func TestPages(t *testing.T) {
	cases := []struct {
		name     string
		carry    int
		chunk    string
		from, to int
	}{
		{"no marker keeps the carried page", 18, "text", 18, 18},
		{"nothing known", 0, "text", 0, 0},
		{"marker at the start", 17, "<!-- page 18 -->\nTitration", 18, 18},
		{"text before a new page", 17, "end of 17\n<!-- Seite 18 -->\nstart of 18", 17, 18},
		{"marker at the very end", 17, "end of 17\n<!-- page 18 -->\n", 17, 17},
		{"several pages", 0, "<!-- p. 3 -->\na\n<!-- página 4 -->\nb\n  <!-- S. 5 -->\r\nc", 3, 5},
		{"a marker inside a sentence is no page", 0, "mark every page with `<!-- page 18 -->` on its own line", 0, 0},
		{"an explained marker keeps the carried page", 4, "write <!-- page 18 --> before the page\nmore", 4, 4},
		{"first text without carry", 0, "intro\n<!-- page 9 -->\nmore", 9, 9},
	}
	for _, c := range cases {
		f, to := Pages(c.carry, c.chunk)
		if f != c.from || to != c.to {
			t.Errorf("%s: got %d–%d, want %d–%d", c.name, f, to, c.from, c.to)
		}
	}
}

func TestAllPages(t *testing.T) {
	got := AllPages([]string{"<!-- page 15 -->\nA", "B", "C\n<!-- page 16 -->\nD", "E"})
	want := [][2]int{{15, 15}, {15, 15}, {15, 16}, {16, 16}}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("chunk %d: got %v, want %v", i, got[i], want[i])
		}
	}
}

func TestNormalize(t *testing.T) {
	if b, err := Normalize(&Book{" ", ""}); b != nil || err != nil {
		t.Errorf("empty book: %v %v", b, err)
	}
	if _, err := Normalize(&Book{"Chemie", ""}); err != ErrIncompleteBook {
		t.Errorf("half a book: %v", err)
	}
	if b, err := Normalize(&Book{" Chemie ", " 3. Auflage "}); err != nil || *b != (Book{"Chemie", "3. Auflage"}) {
		t.Errorf("trim: %v %v", b, err)
	}
}

func TestRefString(t *testing.T) {
	if s := (Ref{Book: "Chemie", Edition: "3. Auflage", PageFrom: 18, PageTo: 19}).String(); s != `"Chemie", 3. Auflage, p. 18–19` {
		t.Errorf("got %s", s)
	}
	if s := (Ref{PageFrom: 4, PageTo: 4}).String(); s != "p. 4" {
		t.Errorf("got %s", s)
	}
}
