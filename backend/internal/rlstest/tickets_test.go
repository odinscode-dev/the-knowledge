package rlstest

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/tickets"
)

// TestTickets_LinksAndHints: a document is linked to tickets by who may change
// it, read_knowledge and documents_for_ticket show the links to who may see it, the
// checker records a resolved ticket from YouTrack, and the hint shows until a linked
// document is changed after the resolution.
func TestTickets_LinksAndHints(t *testing.T) {
	requireDB(t)
	call, _ := apiFor(t)
	writer, dept := queueWriter(t)
	outsider := newUser(t, "user1")
	preflight := map[string]any{"user_confirmed": true, "sources_fully_extracted": true, "chunking_reviewed": true}
	_, sc, _ := mcpTool(t, call, writer, "add_knowledge", map[string]any{
		"title": "Entscheidung zu TKX", "departments": []string{dept}, "entities": []any{}, "relations": []any{},
		"chunks": []string{"Wir machen es so."}, "preflight": preflight,
	})
	doc := sc["document_id"].(string)
	ticket := fmt.Sprintf("TKX-%d", time.Now().UnixNano()%1000000)

	if text, _, isErr := mcpTool(t, call, writer, "link_tickets", map[string]any{"document_id": doc, "add": []string{strings.ToLower(ticket), "TKX-1"}}); isErr || !strings.Contains(text, ticket) {
		t.Fatalf("link: %v %q", isErr, text)
	}
	if text, _, isErr := mcpTool(t, call, writer, "link_tickets", map[string]any{"document_id": doc, "remove": []string{"TKX-1"}}); isErr || strings.Contains(text, "TKX-1,") || strings.Contains(text, "TKX-1.") {
		t.Errorf("unlink: %v %q", isErr, text)
	}
	if text, _, isErr := mcpTool(t, call, writer, "link_tickets", map[string]any{"document_id": doc, "add": []string{"kein ticket"}}); !isErr {
		t.Errorf("an invalid id was accepted: %q", text)
	}
	if text, _, _ := mcpTool(t, call, writer, "read_knowledge", map[string]any{"document_id": doc}); !strings.HasPrefix(text, "Tickets: "+ticket) {
		t.Errorf("read_knowledge must name the tickets: %q", text)
	}
	if text, _, _ := mcpTool(t, call, writer, "documents_for_ticket", map[string]any{"ticket": ticket}); !strings.Contains(text, doc) {
		t.Errorf("documents_for_ticket: %q", text)
	}
	if text, _, _ := mcpTool(t, call, outsider, "documents_for_ticket", map[string]any{"ticket": ticket}); strings.Contains(text, doc) {
		t.Errorf("an outsider must not see the link: %q", text)
	}
	if text, _, isErr := mcpTool(t, call, outsider, "link_tickets", map[string]any{"document_id": doc, "add": []string{"TKX-2"}}); !isErr {
		t.Errorf("an outsider linked: %q", text)
	}

	// The checker asks YouTrack (a fake here) and records the resolution.
	resolved := time.Now().Add(time.Minute) // after the document's last change
	youtrack := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer yt-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/api/issues/")
		if id == ticket {
			fmt.Fprintf(w, `{"idReadable":%q,"summary":"Entscheidung treffen","resolved":%d}`, id, resolved.UnixMilli())
			return
		}
		fmt.Fprintf(w, `{"idReadable":%q,"summary":"offen","resolved":null}`, id)
	}))
	defer youtrack.Close()
	svc, err := tickets.New(testDB, slog.Default(), youtrack.URL, "yt-token", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Check(ctx()); err != nil {
		t.Fatalf("check: %v", err)
	}
	var summary string
	if err := adminDB.Pool().QueryRow(ctx(), `select summary from knowledge.ticket_state where ticket = $1 and resolved_at is not null`, ticket).Scan(&summary); err != nil || summary != "Entscheidung treffen" {
		t.Fatalf("ticket state: %q %v", summary, err)
	}

	hints, err := svc.Hints(ctx(), claims(writer), "TKX")
	if err != nil || len(hints) != 1 || hints[0].Ticket != ticket || len(hints[0].Documents) != 1 {
		t.Fatalf("hints: %+v %v", hints, err)
	}
	if outsiderHints, _ := svc.Hints(ctx(), claims(outsider), "TKX"); len(outsiderHints) != 0 {
		t.Errorf("an outsider must not get the hint: %+v", outsiderHints)
	}
	// Changing the document after the resolution settles the hint.
	if _, err := adminDB.Pool().Exec(ctx(), `update public.documents set changed_at = $2 where id = $1::uuid`, doc, resolved.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if hints, _ := svc.Hints(ctx(), claims(writer), "TKX"); len(hints) != 0 {
		t.Errorf("a document changed after the resolution must settle the hint: %+v", hints)
	}
}
