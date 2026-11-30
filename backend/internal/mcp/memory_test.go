package mcp

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

const memID = "5f0c8a3e-1b2c-4d5e-8f90-123456789abc"

type stubMemory struct {
	entries   []MemoryEntry
	total     int
	err       error
	getErr    error
	forgetErr error
	got       struct {
		claims, project, text, query, id string
		tags                             []string
		limit                            int
	}
	forgotten []string
}

func (m *stubMemory) Remember(_ context.Context, claims, project, text string, tags []string) (MemoryEntry, error) {
	m.got.claims, m.got.project, m.got.text, m.got.tags = claims, project, text, tags
	if m.err != nil {
		return MemoryEntry{}, m.err
	}
	return MemoryEntry{ID: memID, Project: project, Text: text, Tags: tags, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(30 * 24 * time.Hour)}, nil
}

func (m *stubMemory) Recall(_ context.Context, claims, project, query string, limit int) ([]MemoryEntry, error) {
	m.got.claims, m.got.project, m.got.query, m.got.limit = claims, project, query, limit
	return m.entries, m.err
}

func (m *stubMemory) Get(_ context.Context, _, id string) (MemoryEntry, error) {
	m.got.id = id
	if m.getErr != nil {
		return MemoryEntry{}, m.getErr
	}
	return MemoryEntry{ID: id, Project: "TK", Text: "note"}, nil
}

func (m *stubMemory) Forget(_ context.Context, _, id string) error {
	m.forgotten = append(m.forgotten, id)
	return m.forgetErr
}

func (m *stubMemory) List(_ context.Context, claims, project string, limit int) ([]MemoryEntry, int, error) {
	m.got.claims, m.got.project, m.got.limit = claims, project, limit
	return m.entries, m.total, m.err
}

func (m *stubMemory) TTLDays() int { return 30 }

func memoryServer(m Memory, ig Ingester) *Server {
	srv := newTestServerWith(&stubSearcher{}, ig)
	if m != nil {
		srv.SetMemory(m)
	}
	return srv
}

func callMemoryTool(t *testing.T, srv *Server, name, args string) map[string]any {
	t.Helper()
	resp, _, err := srv.Handle(context.Background(), `{"sub":"u1"}`,
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+name+`","arguments":`+args+`}}`))
	if err != nil {
		t.Fatal(err)
	}
	r := decode(t, resp)
	if r.Error != nil {
		t.Fatalf("%s: rpc error %+v", name, r.Error)
	}
	return r.Result.(map[string]any)
}

func TestRemember_PassesArgumentsAndReturnsID(t *testing.T) {
	m := &stubMemory{}
	r := callMemoryTool(t, memoryServer(m, nil), "remember", `{"project":"TK","text":"Decided: X","tags":["decision"]}`)
	if r["isError"] != false {
		t.Fatalf("remember failed: %v", r)
	}
	if m.got.claims != `{"sub":"u1"}` || m.got.project != "TK" || m.got.text != "Decided: X" || len(m.got.tags) != 1 {
		t.Errorf("arguments not passed: %+v", m.got)
	}
	if sc := r["structuredContent"].(map[string]any); sc["id"] != memID {
		t.Errorf("id missing: %v", sc)
	}
	if !strings.Contains(resultText(t, r), memID) {
		t.Errorf("text does not name the id: %s", resultText(t, r))
	}
}

func TestRemember_RequiresProjectAndText(t *testing.T) {
	m := &stubMemory{}
	srv := memoryServer(m, nil)
	for _, args := range []string{`{"project":"TK"}`, `{"text":"x"}`, `{"project":" ","text":"x"}`} {
		if r := callMemoryTool(t, srv, "remember", args); r["isError"] != true {
			t.Errorf("%s: want a tool error, got %v", args, r)
		}
	}
	if m.got.text != "" {
		t.Error("the store was called despite missing arguments")
	}
}

func TestRemember_ReportsMaskingAndStoreErrors(t *testing.T) {
	masked := &maskingMemory{}
	r := callMemoryTool(t, memoryServer(masked, nil), "remember", `{"project":"TK","text":"token=abc123"}`)
	if !strings.Contains(resultText(t, r), "masked") {
		t.Errorf("masking not reported: %s", resultText(t, r))
	}

	full := &stubMemory{err: errors.New("memory full: at most 2000 entries per account")}
	r = callMemoryTool(t, memoryServer(full, nil), "remember", `{"project":"TK","text":"x"}`)
	if r["isError"] != true || !strings.Contains(resultText(t, r), "2000") {
		t.Errorf("the cap must reach the model: %v", r)
	}
}

// maskingMemory stores a different text than it was given, as the real masking does.
type maskingMemory struct{ stubMemory }

func (m *maskingMemory) Remember(ctx context.Context, claims, project, _ string, tags []string) (MemoryEntry, error) {
	return m.stubMemory.Remember(ctx, claims, project, "token=[masked]", tags)
}

func TestRecall_ListsEntriesAndPassesQuery(t *testing.T) {
	m := &stubMemory{entries: []MemoryEntry{
		{ID: memID, Project: "TK", Text: "Open: wire the job", Tags: []string{"open"}, CreatedAt: time.Now().Add(-3 * time.Hour), ExpiresAt: time.Now().Add(30 * 24 * time.Hour)},
	}}
	r := callMemoryTool(t, memoryServer(m, nil), "recall", `{"project":"TK","query":"job","limit":5}`)
	if r["isError"] != false {
		t.Fatalf("recall failed: %v", r)
	}
	if m.got.project != "TK" || m.got.query != "job" || m.got.limit != 5 {
		t.Errorf("arguments not passed: %+v", m.got)
	}
	text := resultText(t, r)
	for _, want := range []string{memID, "Open: wire the job", "[open]", "3 h ago", "another 30 days"} {
		if !strings.Contains(text, want) {
			t.Errorf("recall text lacks %q:\n%s", want, text)
		}
	}
}

func TestRecall_EmptyAndMissingProject(t *testing.T) {
	srv := memoryServer(&stubMemory{}, nil)
	if r := callMemoryTool(t, srv, "recall", `{"project":"TK"}`); r["isError"] != false || !strings.Contains(resultText(t, r), "No memory entries") {
		t.Errorf("empty recall: %v", r)
	}
	if r := callMemoryTool(t, srv, "recall", `{}`); r["isError"] != true {
		t.Errorf("recall without project must fail: %v", r)
	}
}

func TestForget_ChecksIDAndReportsNotFound(t *testing.T) {
	m := &stubMemory{}
	srv := memoryServer(m, nil)
	if r := callMemoryTool(t, srv, "forget", `{"id":"nope"}`); r["isError"] != true || !strings.Contains(resultText(t, r), "UUID") {
		t.Errorf("a non-UUID id must be refused: %v", r)
	}
	if len(m.forgotten) != 0 {
		t.Fatal("the store was called with a bad id")
	}
	if r := callMemoryTool(t, srv, "forget", `{"id":"`+memID+`"}`); r["isError"] != false || m.forgotten[0] != memID {
		t.Errorf("forget: %v %v", r, m.forgotten)
	}
	m.forgetErr = errors.New("no such memory entry, or it is not yours")
	if r := callMemoryTool(t, srv, "forget", `{"id":"`+memID+`"}`); r["isError"] != true || !strings.Contains(resultText(t, r), "not yours") {
		t.Errorf("not found must reach the model: %v", r)
	}
}

func TestListMemory_ShowsAgeExpiryAndPreview(t *testing.T) {
	long := strings.Repeat("word ", 100)
	m := &stubMemory{total: 7, entries: []MemoryEntry{
		{ID: memID, Project: "TK", Text: long, CreatedAt: time.Now().Add(-72 * time.Hour), ExpiresAt: time.Now().Add(10*24*time.Hour + time.Hour)},
	}}
	r := callMemoryTool(t, memoryServer(m, nil), "list_memory", `{}`)
	text := resultText(t, r)
	for _, want := range []string{"1 of 7", memID, "project TK", "3 d ago", "expires in 10 d", "…"} {
		if !strings.Contains(text, want) {
			t.Errorf("list text lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, long) {
		t.Error("list_memory must show a preview, not the whole text")
	}
	if m.got.project != "" {
		t.Errorf("no project given, got %q", m.got.project)
	}
}

const promoteArgs = `"title":"T","text":"body","chunks":["body"],"departments":["Eng"],"entities":[],"relations":[],"preflight":{"user_confirmed":true,"sources_fully_extracted":true,"chunking_reviewed":true}`

func TestPromoteMemory_IngestsThenForgets(t *testing.T) {
	m := &stubMemory{}
	ig := &stubIngester{docID: "doc-1", chunkCount: 1, status: "approved"}
	r := callMemoryTool(t, memoryServer(m, ig), "promote_memory", `{"id":"`+memID+`",`+promoteArgs+`}`)
	if r["isError"] != false {
		t.Fatalf("promote failed: %v", r)
	}
	if ig.gotArgs.title != "T" || ig.gotArgs.text != "body" || len(ig.gotArgs.departments) != 1 {
		t.Errorf("add_knowledge arguments not passed: %+v", ig.gotArgs)
	}
	if len(m.forgotten) != 1 || m.forgotten[0] != memID {
		t.Errorf("entry not forgotten: %v", m.forgotten)
	}
	sc := r["structuredContent"].(map[string]any)
	if sc["document_id"] != "doc-1" || sc["memory_id"] != memID || sc["memory_removed"] != true {
		t.Errorf("structured result: %v", sc)
	}
}

func TestPromoteMemory_KeepsEntryWhenIngestFails(t *testing.T) {
	m := &stubMemory{}
	ig := &stubIngester{}
	// No preflight: add_knowledge's own check refuses it.
	r := callMemoryTool(t, memoryServer(m, ig), "promote_memory", `{"id":"`+memID+`","title":"T","text":"body","chunks":["body"],"departments":["Eng"],"entities":[],"relations":[]}`)
	if r["isError"] != true || !strings.Contains(resultText(t, r), "kept") {
		t.Errorf("want a tool error that keeps the entry: %v", r)
	}
	if len(m.forgotten) != 0 {
		t.Errorf("entry forgotten although nothing was stored: %v", m.forgotten)
	}

	ig.err = errors.New("unknown department")
	r = callMemoryTool(t, memoryServer(m, ig), "promote_memory", `{"id":"`+memID+`",`+promoteArgs+`}`)
	if r["isError"] != true || len(m.forgotten) != 0 {
		t.Errorf("a failed ingest must keep the entry: %v %v", r, m.forgotten)
	}
}

func TestPromoteMemory_UnknownEntryStoresNothing(t *testing.T) {
	m := &stubMemory{getErr: errors.New("no such memory entry, or it is not yours")}
	ig := &stubIngester{docID: "doc-1"}
	r := callMemoryTool(t, memoryServer(m, ig), "promote_memory", `{"id":"`+memID+`",`+promoteArgs+`}`)
	if r["isError"] != true {
		t.Fatalf("want a tool error: %v", r)
	}
	if ig.gotArgs.title != "" {
		t.Error("a document was stored for an entry that does not exist")
	}
}

func TestPromoteMemory_ReportsFailedForget(t *testing.T) {
	m := &stubMemory{forgetErr: errors.New("boom")}
	r := callMemoryTool(t, memoryServer(m, &stubIngester{docID: "doc-1"}), "promote_memory", `{"id":"`+memID+`",`+promoteArgs+`}`)
	if r["isError"] != false || !strings.Contains(resultText(t, r), "forget it yourself") {
		t.Errorf("the document is stored; the leftover entry must be named: %v", r)
	}
	if r["structuredContent"].(map[string]any)["memory_removed"] != false {
		t.Error("memory_removed must be false")
	}
}

func TestPromoteMemory_SchemaIsAddKnowledgePlusID(t *testing.T) {
	def := promoteMemoryToolDefinition()
	add := ingestToolDefinition()
	props := def["inputSchema"].(map[string]any)["properties"].(map[string]any)
	for name := range add["inputSchema"].(map[string]any)["properties"].(map[string]any) {
		_, ok := props[name]
		switch {
		case name == "documents" && ok:
			t.Error("promote_memory must not offer add_knowledge's batch form: one entry, one document")
		case name != "documents" && !ok:
			t.Errorf("promote_memory lacks add_knowledge's %q", name)
		}
	}
	req := def["inputSchema"].(map[string]any)["required"].([]string)
	want := []string{"id", "title", "departments", "entities", "relations", "preflight"}
	if strings.Join(req, ",") != strings.Join(want, ",") {
		t.Errorf("required: %v, want %v", req, want)
	}
	// Building it must not change add_knowledge's own definition.
	if _, ok := ingestToolDefinition()["inputSchema"].(map[string]any)["properties"].(map[string]any)["id"]; ok {
		t.Error("add_knowledge gained an id")
	}
}

func TestMemoryTools_UnavailableWithoutStore(t *testing.T) {
	srv := memoryServer(nil, nil)
	for _, name := range []string{"remember", "recall", "forget", "list_memory", "promote_memory"} {
		if r := callMemoryTool(t, srv, name, `{"project":"TK","text":"x","id":"`+memID+`"}`); r["isError"] != true || !strings.Contains(resultText(t, r), "not available") {
			t.Errorf("%s: %v", name, r)
		}
	}
}

func TestMemoryTools_Annotations(t *testing.T) {
	for name, want := range map[string]bool{"recall": true, "list_memory": true, "remember": false, "forget": false, "promote_memory": false} {
		if got := annotationsFor(registryByName[name].hint)["readOnlyHint"]; got != want {
			t.Errorf("%s readOnlyHint = %v, want %v", name, got, want)
		}
	}
	if annotationsFor(registryByName["forget"].hint)["destructiveHint"] != true {
		t.Error("forget deletes for good and must be destructive")
	}
}
