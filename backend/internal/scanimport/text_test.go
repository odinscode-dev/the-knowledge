package scanimport

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/odinscode-dev/the-knowledge/internal/chunk"
	"github.com/odinscode-dev/the-knowledge/internal/source"
)

func TestCleanPage(t *testing.T) {
	in := "2.3 Titration\nBei der Titration wird die Konzen-\ntration einer Lösung be-\nstimmt, indem man\neine Maßlösung zugibt.\n\n- Bürette\n- Erlenmeyerkolben\n"
	want := "2.3 Titration\nBei der Titration wird die Konzentration einer Lösung bestimmt, indem man eine Maßlösung zugibt.\n\n- Bürette\n- Erlenmeyerkolben"
	if got := CleanPage(in); got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestCleanPage_KeepsHyphenBeforeUpperCase(t *testing.T) {
	if got := CleanPage("Säure-\nBase-Reaktion"); got != "Säure- Base-Reaktion" {
		t.Errorf("got %q", got)
	}
}

func TestDropRunningHeads(t *testing.T) {
	pages := []string{
		"Kapitel 3 Säuren\nText eins.\n17",
		"Kapitel 3 Säuren\nText zwei.\n18",
		"Kapitel 3 Säuren\nText drei.\nSeite 19",
	}
	got := DropRunningHeads(pages)
	for i, want := range []string{"Text eins.", "Text zwei.", "Text drei."} {
		if got[i] != want {
			t.Errorf("page %d: got %q, want %q", i, got[i], want)
		}
	}
	// Fewer than three pages: only lone page numbers go.
	if got := DropRunningHeads([]string{"Kapitel 3\nA\n5", "Kapitel 3\nB"}); got[0] != "Kapitel 3\nA" || got[1] != "Kapitel 3\nB" {
		t.Errorf("short run: %q", got)
	}
}

func TestAssembleAndSplit(t *testing.T) {
	text := Assemble([]TextPage{{17, "Absatz eins.\n\nAbsatz zwei."}, {18, strings.Repeat("Ein langer Satz über Säuren. ", 60)}, {0, ""}})
	if !strings.HasPrefix(text, "<!-- page 17 -->\n\nAbsatz eins.") || !strings.Contains(text, "<!-- page 18 -->") {
		t.Fatalf("assembled: %q", text)
	}
	chunks := Split(text, 800)
	if strings.Join(chunks, "") != text {
		t.Fatal("chunks do not give back the text")
	}
	for i, c := range chunks {
		if n := utf8.RuneCountInString(c); n > 800 {
			t.Errorf("chunk %d has %d characters", i, n)
		}
	}
	if !strings.HasPrefix(chunks[1], "<!-- page 18 -->") {
		t.Errorf("a new page should start a chunk: %q", chunks[1][:30])
	}
}

// A blank last page with a printed number keeps its marker, and the assembled
// text still splits into chunks that pass the store's check.
func TestAssemble_blankLastPageStillValidates(t *testing.T) {
	text := Assemble([]TextPage{{Printed: 1, Text: "Hello world."}, {Printed: 2, Text: ""}})
	if !strings.Contains(text, source.Marker(2)) {
		t.Fatalf("marker of the blank page is missing: %q", text)
	}
	if err := chunk.ValidateChunks(text, Split(text, 800), 800); err != nil {
		t.Fatalf("chunks of %q do not validate: %v", text, err)
	}
}

// A second Store of the same import while the first runs is refused before it
// touches anything.
func TestStore_refusesAConcurrentStoreOfTheSameImport(t *testing.T) {
	s := &Service{}
	s.storing.Store("imp-1", struct{}{})
	if _, err := s.Store(t.Context(), `{}`, "imp-1", Finish{}); err != ErrNotReady {
		t.Fatalf("err = %v, want ErrNotReady", err)
	}
}
