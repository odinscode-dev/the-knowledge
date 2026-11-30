package tasks

import (
	"strings"
	"testing"
	"time"
)

func TestReport_GroupsTasksByOutcomeAndKeepsTheLog(t *testing.T) {
	created := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	d := Detail{
		Summary: Summary{
			Title:     "Tickets aufräumen",
			CreatedAt: created,
			Counts:    Counts{Done: 1, NeedsInput: 1, Failed: 1, Open: 1, InProgress: 1, Total: 5},
		},
		Instructions: "Jedes Ticket prüfen.",
		Items: []Item{
			{Ref: "TK-1", Title: "Tippfehler", Status: StatusDone, Note: "korrigiert"},
			{Ref: "TK-2", Title: "Löschen?", Status: StatusNeedsInput, Note: "Soll das\nweg?"},
			{Title: "Ohne Nummer", Status: StatusFailed, Note: "kein Zugriff", Answer: "nochmal"},
			{Ref: "TK-4", Title: "Offen", Status: StatusOpen},
			{Ref: "TK-5", Title: "Angefangen", Status: StatusInProgress},
		},
	}
	log := []LogEntry{{At: created.Add(time.Minute), Kind: "done", Ref: "TK-1", Entry: "korrigiert"}}
	r := Report(d, log, created.Add(time.Hour))

	for _, want := range []string{
		"# Report: Tickets aufräumen",
		"closed 2026-11-27 10:00. 5 task(s): 1 done, 1 waiting for the user, 1 failed, 2 not done.",
		"## Instruction\n\nJedes Ticket prüfen.",
		"## Done (1)\n\n- TK-1 Tippfehler: korrigiert",
		"## Waiting for the user (1)\n\n- TK-2 Löschen?: Soll das weg?",
		"## Failed (1)\n\n- Ohne Nummer: kein Zugriff (answer: nochmal)",
		"## Not done (2)\n\n- TK-4 Offen\n- TK-5 Angefangen",
		"## Log\n\n- 2026-11-27 09:01 done [TK-1]: korrigiert",
	} {
		if !strings.Contains(r, want) {
			t.Errorf("report misses %q:\n%s", want, r)
		}
	}
}

func TestReport_LeavesOutEmptySections(t *testing.T) {
	d := Detail{Summary: Summary{Title: "x", Counts: Counts{Done: 1, Total: 1}}, Items: []Item{{Title: "a", Status: StatusDone}}}
	r := Report(d, nil, time.Now())
	for _, absent := range []string{"Waiting", "Failed", "Not done", "## Log", "## Instruction"} {
		if strings.Contains(r, absent) {
			t.Errorf("report has an empty section %q:\n%s", absent, r)
		}
	}
}
