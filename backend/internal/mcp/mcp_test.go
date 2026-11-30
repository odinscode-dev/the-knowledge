package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
	"github.com/odinscode-dev/the-knowledge/internal/docvalidity"
	"github.com/odinscode-dev/the-knowledge/internal/search"
	"github.com/odinscode-dev/the-knowledge/internal/source"
)

type stubSearcher struct {
	results   []search.Result
	truncated bool
	err       error
	gotArgs   struct {
		claims      string
		tool        string
		query       string
		limit       int
		deptInclude []string
		deptExclude []string
		filter      docfilter.Filter
	}
}

func (s *stubSearcher) Search(_ context.Context, claimsJSON, tool, query string, limit int, deptInclude, deptExclude []string, filter docfilter.Filter) ([]search.Result, bool, error) {
	s.gotArgs.filter = filter
	s.gotArgs.claims = claimsJSON
	s.gotArgs.tool = tool
	s.gotArgs.query = query
	s.gotArgs.limit = limit
	s.gotArgs.deptInclude = deptInclude
	s.gotArgs.deptExclude = deptExclude
	return s.results, s.truncated, s.err
}

type stubIngester struct {
	status      string
	docID       string
	chunkCount  int
	graphStatus GraphEnrichmentStatus
	err         error
	gotArgs     struct {
		claims      string
		title       string
		text        string
		contentType string
		chunks      []string
		departments []string
		entities    []GraphEntityArg
		relations   []GraphRelationArg
		window      docvalidity.Window
		approveNow  *bool
		book        *source.Book
	}
}

func (i *stubIngester) AddDocument(
	_ context.Context,
	claimsJSON, title, text, contentType string,
	chunks []string,
	departments []string,
	entities []GraphEntityArg,
	relations []GraphRelationArg,
	window docvalidity.Window,
	approveNow *bool,
	book *source.Book,
) (string, int, string, WriteOutcome, error) {
	i.gotArgs.book = book
	i.gotArgs.approveNow = approveNow
	i.gotArgs.window = window
	i.gotArgs.claims = claimsJSON
	i.gotArgs.title = title
	i.gotArgs.text = text
	i.gotArgs.contentType = contentType
	i.gotArgs.chunks = chunks
	i.gotArgs.departments = departments
	i.gotArgs.entities = entities
	i.gotArgs.relations = relations
	return i.docID, i.chunkCount, i.status, WriteOutcome{IndexStatus: "indexing", Graph: i.graphStatus}, i.err
}

type stubUpdater struct {
	versions struct {
		list     []VersionInfo
		content  VersionContent
		err      error
		docID    string
		number   int
		restored bool
	}
	approval struct {
		approved, rejected []string
		err                error
	}
	status      string
	chunkCount  int
	graphStatus GraphEnrichmentStatus
	err         error
	validity    struct {
		result docvalidity.Result
		err    error
		docID  string
		change docvalidity.Change
		calls  int
	}
	gotArgs struct {
		claims      string
		docID       string
		title       string
		text        string
		contentType string
		chunks      []string
		entities    []GraphEntityArg
		relations   []GraphRelationArg
		book        *source.Book
	}
}

func (u *stubUpdater) UpdateDocument(
	_ context.Context,
	claimsJSON, docID, title, text, contentType string,
	chunks []string,
	entities []GraphEntityArg,
	relations []GraphRelationArg,
	book *source.Book,
) (int, string, WriteOutcome, error) {
	u.gotArgs.book = book
	u.gotArgs.claims = claimsJSON
	u.gotArgs.docID = docID
	u.gotArgs.title = title
	u.gotArgs.text = text
	u.gotArgs.contentType = contentType
	u.gotArgs.chunks = chunks
	u.gotArgs.entities = entities
	u.gotArgs.relations = relations
	return u.chunkCount, u.status, WriteOutcome{IndexStatus: "indexing", Graph: u.graphStatus}, u.err
}

type stubDeleter struct {
	err     error
	gotArgs struct {
		claims string
		docID  string
	}
	purge struct {
		docID    string
		from, to *int
	}
	purged int
}

func (d *stubDeleter) PurgeVersions(_ context.Context, _, docID string, from, to *int) (int, error) {
	d.purge.docID, d.purge.from, d.purge.to = docID, from, to
	return d.purged, d.err
}

func (d *stubDeleter) DeleteDocument(_ context.Context, claimsJSON, docID string) error {
	d.gotArgs.claims = claimsJSON
	d.gotArgs.docID = docID
	return d.err
}

type stubGroups struct {
	users     []UserInfo
	members   []GroupMember
	membersOf string
	groups    []Group
	group     Group
	err       error
	gotArgs   struct {
		claims      string
		name        string
		description string
		group       string
		user        string
	}
}

func (g *stubGroups) ListGroups(_ context.Context, claimsJSON string) ([]Group, error) {
	g.gotArgs.claims = claimsJSON
	return g.groups, g.err
}

func (g *stubGroups) CreateGroup(_ context.Context, claimsJSON, name, description string) (Group, error) {
	g.gotArgs.claims = claimsJSON
	g.gotArgs.name = name
	g.gotArgs.description = description
	return g.group, g.err
}

func (g *stubGroups) RenameGroup(_ context.Context, claimsJSON, groupRef, name, description string) (Group, error) {
	g.gotArgs.claims = claimsJSON
	g.gotArgs.group = groupRef
	g.gotArgs.name = name
	g.gotArgs.description = description
	return g.group, g.err
}

func (g *stubGroups) DeleteGroup(_ context.Context, claimsJSON, groupRef string) error {
	g.gotArgs.claims = claimsJSON
	g.gotArgs.group = groupRef
	return g.err
}

func (g *stubGroups) AddGroupMember(_ context.Context, claimsJSON, groupRef, userRef string) error {
	g.gotArgs.claims = claimsJSON
	g.gotArgs.group = groupRef
	g.gotArgs.user = userRef
	return g.err
}

func (g *stubGroups) RemoveGroupMember(_ context.Context, claimsJSON, groupRef, userRef string) error {
	g.gotArgs.claims = claimsJSON
	g.gotArgs.group = groupRef
	g.gotArgs.user = userRef
	return g.err
}

type stubExplorer struct {
	results []ExploreResult
	err     error
	gotArgs struct {
		claims  string
		seed    string
		maxHops int
	}
}

func (e *stubExplorer) Explore(_ context.Context, claimsJSON, seed string, maxHops int) ([]ExploreResult, error) {
	e.gotArgs.claims = claimsJSON
	e.gotArgs.seed = seed
	e.gotArgs.maxHops = maxHops
	return e.results, e.err
}

type stubAttachments struct {
	info    AttachmentInfo
	list    []AttachmentInfo
	err     error
	gotArgs struct {
		claims       string
		docID        string
		filename     string
		contentType  string
		data         []byte
		attachmentID string
	}
}

func (a *stubAttachments) UploadAttachment(_ context.Context, claimsJSON, docID, filename, contentType string, data []byte) (AttachmentInfo, error) {
	a.gotArgs.claims = claimsJSON
	a.gotArgs.docID = docID
	a.gotArgs.filename = filename
	a.gotArgs.contentType = contentType
	a.gotArgs.data = data
	return a.info, a.err
}

func (a *stubAttachments) ListAttachments(_ context.Context, claimsJSON, docID string) ([]AttachmentInfo, error) {
	a.gotArgs.claims = claimsJSON
	a.gotArgs.docID = docID
	return a.list, a.err
}

func (a *stubAttachments) DeleteAttachment(_ context.Context, claimsJSON, attachmentID string) error {
	a.gotArgs.claims = claimsJSON
	a.gotArgs.attachmentID = attachmentID
	return a.err
}

type stubExpiry struct {
	docs    []ExpiringDocument
	err     error
	gotArgs struct {
		claims string
		days   int
	}
}

func (e *stubExpiry) ExpiringSoon(_ context.Context, claimsJSON string, days int) ([]ExpiringDocument, error) {
	e.gotArgs.claims = claimsJSON
	e.gotArgs.days = days
	return e.docs, e.err
}

func newTestServer(s Searcher) *Server {
	return NewServer(s, &stubIngester{}, &stubUpdater{}, &stubDeleter{}, &stubGroups{}, nil, nil, &stubAttachments{}, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func newTestServerWith(s Searcher, ig Ingester) *Server {
	return NewServer(s, ig, &stubUpdater{}, &stubDeleter{}, &stubGroups{}, nil, nil, &stubAttachments{}, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func newTestServerWithUpdater(u Updater) *Server {
	return NewServer(&stubSearcher{}, &stubIngester{}, u, &stubDeleter{}, &stubGroups{}, nil, nil, &stubAttachments{}, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func newTestServerWithDeleter(d Deleter) *Server {
	return NewServer(&stubSearcher{}, &stubIngester{}, &stubUpdater{}, d, &stubGroups{}, nil, nil, &stubAttachments{}, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func newTestServerWithGroups(g GroupManager) *Server {
	return NewServer(&stubSearcher{}, &stubIngester{}, &stubUpdater{}, &stubDeleter{}, g, nil, nil, &stubAttachments{}, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func newTestServerWithAttachments(at AttachmentManager) *Server {
	return NewServer(&stubSearcher{}, &stubIngester{}, &stubUpdater{}, &stubDeleter{}, &stubGroups{}, nil, nil, at, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func newTestServerWithExplorer(ex Explorer) *Server {
	return NewServer(&stubSearcher{}, &stubIngester{}, &stubUpdater{}, &stubDeleter{}, &stubGroups{}, nil, ex, &stubAttachments{}, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func newTestServerWithExpiry(e ExpiryChecker) *Server {
	return NewServer(&stubSearcher{}, &stubIngester{}, &stubUpdater{}, &stubDeleter{}, &stubGroups{}, nil, nil, &stubAttachments{}, e, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func newTestServerWithAudit(a AuditReader) *Server {
	return NewServer(&stubSearcher{}, &stubIngester{}, &stubUpdater{}, &stubDeleter{}, &stubGroups{}, nil, nil, &stubAttachments{}, nil, a, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

type stubAudit struct {
	events    []AuditEvent
	err       error
	gotFilter AuditFilter
}

func (a *stubAudit) ReadAuditLog(_ context.Context, _ string, f AuditFilter) ([]AuditEvent, error) {
	a.gotFilter = f
	return a.events, a.err
}

func TestReadAuditPassesFilters(t *testing.T) {
	au := &stubAudit{events: []AuditEvent{{OccurredAt: "2026-09-28T20:00:00Z", ActorName: "Birgitt", TargetType: "department", Action: "create", Detail: map[string]any{"name": "Alganize"}}}}
	srv := newTestServerWithAudit(au)
	resp, _, err := srv.Handle(context.Background(), `{"sub":"admin"}`,
		[]byte(`{"jsonrpc":"2.0","id":40,"method":"tools/call","params":{"name":"read_audit_log","arguments":{"actor":"Birgitt","limit":10}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if au.gotFilter.Actor != "Birgitt" || au.gotFilter.Limit != 10 {
		t.Fatalf("filter not threaded: %+v", au.gotFilter)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != false {
		t.Fatalf("want isError false, got %v", result["isError"])
	}
}

func TestReadAuditForbiddenForNonAdmin(t *testing.T) {
	au := &stubAudit{err: ErrAuditForbidden}
	srv := newTestServerWithAudit(au)
	resp, _, _ := srv.Handle(context.Background(), `{"sub":"bob"}`,
		[]byte(`{"jsonrpc":"2.0","id":41,"method":"tools/call","params":{"name":"read_audit_log","arguments":{}}}`))
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true for non-admin, got %v", result)
	}
}

func TestReadAuditUnavailableWhenNil(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":42,"method":"tools/call","params":{"name":"read_audit_log","arguments":{}}}`))
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true when audit is not configured, got %v", result)
	}
}

func decode(t *testing.T, b []byte) rpcResponse {
	t.Helper()
	var r rpcResponse
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatalf("unmarshal response: %v (%s)", err, b)
	}
	return r
}

func TestInitializeEchoesProtocolVersion(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	resp, isNotif, err := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`))
	if err != nil || isNotif {
		t.Fatalf("unexpected: err=%v notif=%v", err, isNotif)
	}
	r := decode(t, resp)
	result := r.Result.(map[string]any)
	if result["protocolVersion"] != "2025-03-26" {
		t.Fatalf("want echoed protocol version, got %v", result["protocolVersion"])
	}
	if _, ok := result["serverInfo"]; !ok {
		t.Fatal("missing serverInfo")
	}
}

// A fresh agent has no other way to discover the customer's onboarding
// document (there is no "get the reference doc" tool, only search_knowledge)
// or to learn it must ask before writing to CLAUDE.md/AGENTS.md — both must
// survive in the instructions text, or a connecting agent silently loses
// this guidance.
func TestInitializeInstructionsPointToOnboardingDoc(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	resp, _, err := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
	if err != nil {
		t.Fatalf("unexpected: %v", err)
	}
	r := decode(t, resp)
	result := r.Result.(map[string]any)
	instructions, _ := result["instructions"].(string)

	if !strings.Contains(instructions, onboardingDocTitle) {
		t.Fatalf("instructions do not mention the onboarding doc title %q: %s", onboardingDocTitle, instructions)
	}
	if !strings.Contains(instructions, "ask") {
		t.Fatalf("instructions do not tell the agent to ask before writing to its own config file: %s", instructions)
	}
	if !strings.Contains(instructions, "the-knowledge:start") || !strings.Contains(instructions, "the-knowledge:end") {
		t.Fatalf("instructions do not specify removable delimiter markers: %s", instructions)
	}
}

func TestNotificationYieldsNoResponse(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	resp, isNotif, err := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	if err != nil || !isNotif || resp != nil {
		t.Fatalf("want notification with nil response, got resp=%s notif=%v err=%v", resp, isNotif, err)
	}
}

func TestToolsListContainsSearchTool(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	r := decode(t, resp)
	tools := r.Result.(map[string]any)["tools"].([]any)
	if len(tools) != 85 {
		t.Fatalf("want 85 tools, got %d", len(tools))
	}
	if tools[0].(map[string]any)["name"] != toolName {
		t.Fatalf("want %s first, got %v", toolName, tools[0].(map[string]any)["name"])
	}
}

func TestToolsCallPassesClaimsAndArgs(t *testing.T) {
	stub := &stubSearcher{results: []search.Result{
		{DocumentID: "d1", ChunkIndex: 0, Content: "inhalt", Score: 0.5, Title: "Titel", Valid: true},
	}}
	srv := newTestServer(stub)
	resp, _, err := srv.Handle(context.Background(), `{"sub":"alice"}`,
		[]byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"search_knowledge","arguments":{"query":"vertrag","limit":5}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if stub.gotArgs.claims != `{"sub":"alice"}` || stub.gotArgs.tool != toolName ||
		stub.gotArgs.query != "vertrag" || stub.gotArgs.limit != 5 {
		t.Fatalf("args not threaded: %+v", stub.gotArgs)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != false {
		t.Fatalf("want isError false, got %v", result["isError"])
	}
	if len(result["content"].([]any)) == 0 {
		t.Fatal("want content")
	}
}

// a caller relying only on the text content (not
// structuredContent) must still see that the list may be incomplete.
func TestToolsCallSurfacesTruncatedFlag(t *testing.T) {
	stub := &stubSearcher{
		results: []search.Result{
			{DocumentID: "d1", ChunkIndex: 0, Content: "inhalt", Score: 0.5, Title: "Titel", Valid: true},
		},
		truncated: true,
	}
	srv := newTestServer(stub)
	resp, _, err := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"search_knowledge","arguments":{"query":"vertrag"}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	result := decode(t, resp).Result.(map[string]any)
	structured := result["structuredContent"].(map[string]any)
	if structured["truncated"] != true {
		t.Fatalf("want structuredContent.truncated=true, got %v", structured["truncated"])
	}
	text := result["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "NOT exhaustive") {
		t.Fatalf("want text to warn about truncation, got: %s", text)
	}
}

func TestToolsCallDoesNotWarnWhenNotTruncated(t *testing.T) {
	stub := &stubSearcher{results: []search.Result{
		{DocumentID: "d1", ChunkIndex: 0, Content: "inhalt", Score: 0.5, Title: "Titel", Valid: true},
	}}
	srv := newTestServer(stub)
	resp, _, err := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"search_knowledge","arguments":{"query":"vertrag"}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	result := decode(t, resp).Result.(map[string]any)
	structured := result["structuredContent"].(map[string]any)
	if structured["truncated"] != false {
		t.Fatalf("want structuredContent.truncated=false, got %v", structured["truncated"])
	}
	text := result["content"].([]any)[0].(map[string]any)["text"].(string)
	if strings.Contains(text, "NOT exhaustive") {
		t.Fatalf("did not want a truncation warning in: %s", text)
	}
}

func TestToolsCallUnknownToolIsToolError(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"nope","arguments":{}}}`))
	r := decode(t, resp)
	if r.Error != nil {
		t.Fatalf("unknown tool should be a tool result, not a protocol error: %+v", r.Error)
	}
	if r.Result.(map[string]any)["isError"] != true {
		t.Fatal("want isError true for unknown tool")
	}
	text := r.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "reconnect") || !strings.Contains(text, "list_tools") {
		t.Errorf("the message must point to reconnecting and list_tools: %s", text)
	}
}

func TestToolsCallSearchErrorIsToolError(t *testing.T) {
	srv := newTestServer(&stubSearcher{err: errors.New("boom")})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"search_knowledge","arguments":{"query":"x"}}}`))
	r := decode(t, resp)
	if r.Error != nil {
		t.Fatalf("search error should surface as tool error, got protocol error %+v", r.Error)
	}
	if r.Result.(map[string]any)["isError"] != true {
		t.Fatal("want isError true on search failure")
	}
}

func TestUnknownMethod(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":6,"method":"does/not/exist"}`))
	r := decode(t, resp)
	if r.Error == nil || r.Error.Code != codeMethodNotFound {
		t.Fatalf("want method-not-found error, got %+v", r.Error)
	}
}

func TestParseError(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	resp, _, _ := srv.Handle(context.Background(), "{}", []byte(`{not json`))
	r := decode(t, resp)
	if r.Error == nil || r.Error.Code != codeParseError {
		t.Fatalf("want parse error, got %+v", r.Error)
	}
}

func TestToolsListIncludesIngest(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":7,"method":"tools/list"}`))
	tools := decode(t, resp).Result.(map[string]any)["tools"].([]any)
	names := map[string]bool{}
	for _, tl := range tools {
		names[tl.(map[string]any)["name"].(string)] = true
	}
	if !names[toolName] || !names[ingestToolName] {
		t.Fatalf("want both tools listed, got %v", names)
	}
}

func TestAddKnowledgePassesArgs(t *testing.T) {
	ig := &stubIngester{docID: "doc-1", chunkCount: 2}
	srv := newTestServerWith(&stubSearcher{}, ig)
	resp, _, err := srv.Handle(context.Background(), `{"sub":"bob"}`,
		[]byte(`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"add_knowledge","arguments":{"title":"T","text":"body","chunks":["body"],"entities":[],"relations":[],"preflight":{"user_confirmed":true,"sources_fully_extracted":true,"chunking_reviewed":true}}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if ig.gotArgs.claims != `{"sub":"bob"}` || ig.gotArgs.title != "T" ||
		ig.gotArgs.text != "body" ||
		len(ig.gotArgs.chunks) != 1 || ig.gotArgs.chunks[0] != "body" {
		t.Fatalf("args not threaded: %+v", ig.gotArgs)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != false {
		t.Fatalf("want isError false, got %v", result["isError"])
	}
}

func TestAddKnowledgePassesDepartments(t *testing.T) {
	ig := &stubIngester{docID: "doc-1", chunkCount: 1}
	srv := newTestServerWith(&stubSearcher{}, ig)
	resp, _, err := srv.Handle(context.Background(), `{"sub":"bob"}`,
		[]byte(`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"add_knowledge","arguments":{"title":"T","text":"body","chunks":["body"],"departments":["Engineering","Legal"],"entities":[],"relations":[],"preflight":{"user_confirmed":true,"sources_fully_extracted":true,"chunking_reviewed":true}}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(ig.gotArgs.departments) != 2 || ig.gotArgs.departments[0] != "Engineering" || ig.gotArgs.departments[1] != "Legal" {
		t.Fatalf("departments not threaded: %+v", ig.gotArgs.departments)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != false {
		t.Fatalf("want isError false, got %v", result["isError"])
	}
}

func TestAddKnowledgeDefaultsToNoDepartments(t *testing.T) {
	ig := &stubIngester{docID: "doc-1", chunkCount: 1}
	srv := newTestServerWith(&stubSearcher{}, ig)
	_, _, err := srv.Handle(context.Background(), `{"sub":"bob"}`,
		[]byte(`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"add_knowledge","arguments":{"title":"T","text":"body","chunks":["body"],"entities":[],"relations":[],"preflight":{"user_confirmed":true,"sources_fully_extracted":true,"chunking_reviewed":true}}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(ig.gotArgs.departments) != 0 {
		t.Fatalf("want no departments, got %+v", ig.gotArgs.departments)
	}
}

func TestAddKnowledgePassesCallerSuppliedGraph(t *testing.T) {
	ig := &stubIngester{docID: "doc-1", chunkCount: 1}
	srv := newTestServerWith(&stubSearcher{}, ig)
	resp, _, err := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":15,"method":"tools/call","params":{"name":"add_knowledge","arguments":{
			"title":"T","text":"body",
			"chunks":["body"],
			"entities":[{"id":"e1","name":"Example GmbH","type":"company"},{"id":"e2","name":"Alex","type":"person"}],
			"relations":[{"from":"e1","to":"e2","type":"employs"}],
			"preflight":{"user_confirmed":true,"sources_fully_extracted":true,"chunking_reviewed":true}
		}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(ig.gotArgs.entities) != 2 || ig.gotArgs.entities[0].Name != "Example GmbH" {
		t.Fatalf("entities not threaded: %+v", ig.gotArgs.entities)
	}
	if len(ig.gotArgs.relations) != 1 || ig.gotArgs.relations[0].From != "e1" ||
		ig.gotArgs.relations[0].To != "e2" || ig.gotArgs.relations[0].Type != "employs" {
		t.Fatalf("relations not threaded: %+v", ig.gotArgs.relations)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != false {
		t.Fatalf("want isError false, got %v", result["isError"])
	}
}

// TestAddKnowledgeSurfacesGraphFailure is the regression test for
// before this fix, a failed GraphRAG enrichment
// was logged server-side and nothing else — the tool's response looked
// identical whether enrichment succeeded or failed. Both the response text
// (what the model actually reads) and structuredContent (what a programmatic
// caller reads) must show the failure.
func TestAddKnowledgeSurfacesGraphFailure(t *testing.T) {
	ig := &stubIngester{docID: "doc-1", chunkCount: 1, graphStatus: GraphEnrichmentStatus{Status: "failed", Detail: "claude call failed: rate limited"}}
	srv := newTestServerWith(&stubSearcher{}, ig)
	resp, _, err := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":16,"method":"tools/call","params":{"name":"add_knowledge","arguments":{"title":"T","text":"body","chunks":["body"],"entities":[],"relations":[],"preflight":{"user_confirmed":true,"sources_fully_extracted":true,"chunking_reviewed":true}}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	result := decode(t, resp).Result.(map[string]any)
	content := result["content"].([]any)[0].(map[string]any)
	text := content["text"].(string)
	if !strings.Contains(text, "Graph enrichment failed") || !strings.Contains(text, "rate limited") {
		t.Fatalf("want the graph failure visible in the response text, got %q", text)
	}
	sc := result["structuredContent"].(map[string]any)
	if sc["graph_status"] != "failed" {
		t.Fatalf("want structuredContent.graph_status = failed, got %v", sc["graph_status"])
	}
}

func TestAddKnowledgeRequiresTitleAndText(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"add_knowledge","arguments":{"title":"only title"}}}`))
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true for missing text, got %v", result)
	}
}

func TestAddKnowledgeSurfacesError(t *testing.T) {
	ig := &stubIngester{err: errors.New("chunks do not reconstruct the original text")}
	srv := newTestServerWith(&stubSearcher{}, ig)
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"add_knowledge","arguments":{"title":"T","text":"b","chunks":["b"],"entities":[],"relations":[],"preflight":{"user_confirmed":true,"sources_fully_extracted":true,"chunking_reviewed":true}}}}`))
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true, got %v", result)
	}
}

// TestAddKnowledgeRequiresEntitiesAndRelations is the regression test for
// entities/relations must be explicitly addressed
// on every add_knowledge call — omitting either one is rejected with a clear
// error, never silently accepted as "no graph data" the way it was before
// (399/399 documents in the actual corpus ended up with none, checked live).
// An explicitly empty array, in contrast, must be accepted — see
// TestAddKnowledgePassesArgs.
func TestAddKnowledgeRequiresEntitiesAndRelations(t *testing.T) {
	cases := []string{
		`{"title":"T","text":"body","chunks":["body"]}`,                // both omitted
		`{"title":"T","text":"body","chunks":["body"],"entities":[]}`,  // relations omitted
		`{"title":"T","text":"body","chunks":["body"],"relations":[]}`, // entities omitted
	}
	for _, args := range cases {
		ig := &stubIngester{docID: "doc-1", chunkCount: 1}
		srv := newTestServerWith(&stubSearcher{}, ig)
		resp, _, err := srv.Handle(context.Background(), "{}",
			[]byte(`{"jsonrpc":"2.0","id":21,"method":"tools/call","params":{"name":"add_knowledge","arguments":`+args+`}}`))
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		result := decode(t, resp).Result.(map[string]any)
		if result["isError"] != true {
			t.Fatalf("args %s: want isError true when entities/relations omitted, got %v", args, result)
		}
		content := result["content"].([]any)[0].(map[string]any)
		if !strings.Contains(content["text"].(string), "entities and relations are required") {
			t.Fatalf("args %s: want a clear reminder message, got %q", args, content["text"])
		}
	}
}

// TestAddKnowledgeRequiresChunks is the regression test for
// the calling agent must split text into chunks
// itself — a call without a split (no chunks, no marker in text) is
// rejected outright, never silently replaced by a mechanical fallback algorithm.
func TestAddKnowledgeRequiresChunks(t *testing.T) {
	ig := &stubIngester{docID: "doc-1", chunkCount: 1}
	srv := newTestServerWith(&stubSearcher{}, ig)
	resp, _, err := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":51,"method":"tools/call","params":{"name":"add_knowledge","arguments":{"title":"T","text":"body","entities":[],"relations":[]}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true when chunks omitted, got %v", result)
	}
	content := result["content"].([]any)[0].(map[string]any)
	if !strings.Contains(content["text"].(string), "no chunk split") {
		t.Fatalf("want a clear reminder message, got %q", content["text"])
	}
}

// TestAddKnowledgeRequiresPreflight is the regression test for
// the calling agent must self-report having shown
// the user this exact content and gotten explicit confirmation (plus the
// other two self-checks) — omitting the field entirely is rejected.
func TestAddKnowledgeRequiresPreflight(t *testing.T) {
	ig := &stubIngester{docID: "doc-1", chunkCount: 1}
	srv := newTestServerWith(&stubSearcher{}, ig)
	resp, _, err := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":53,"method":"tools/call","params":{"name":"add_knowledge","arguments":{"title":"T","text":"body","chunks":["body"],"entities":[],"relations":[]}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true when preflight omitted, got %v", result)
	}
	content := result["content"].([]any)[0].(map[string]any)
	if !strings.Contains(content["text"].(string), "preflight is required") {
		t.Fatalf("want a clear reminder message, got %q", content["text"])
	}
}

// TestAddKnowledgeRequiresPreflightAllTrue covers the second half of the preflight rule:
// preflight present but with any field false (not merely omitted) must also
// be rejected, naming exactly which check is not yet true.
func TestAddKnowledgeRequiresPreflightAllTrue(t *testing.T) {
	cases := []struct {
		preflight string
		wantNamed string
	}{
		{`{"user_confirmed":false,"sources_fully_extracted":true,"chunking_reviewed":true}`, "user_confirmed"},
		{`{"user_confirmed":true,"sources_fully_extracted":false,"chunking_reviewed":true}`, "sources_fully_extracted"},
		{`{"user_confirmed":true,"sources_fully_extracted":true,"chunking_reviewed":false}`, "chunking_reviewed"},
	}
	for _, c := range cases {
		ig := &stubIngester{docID: "doc-1", chunkCount: 1}
		srv := newTestServerWith(&stubSearcher{}, ig)
		args := `{"title":"T","text":"body","chunks":["body"],"entities":[],"relations":[],"preflight":` + c.preflight + `}`
		resp, _, err := srv.Handle(context.Background(), "{}",
			[]byte(`{"jsonrpc":"2.0","id":54,"method":"tools/call","params":{"name":"add_knowledge","arguments":`+args+`}}`))
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		result := decode(t, resp).Result.(map[string]any)
		if result["isError"] != true {
			t.Fatalf("preflight %s: want isError true, got %v", c.preflight, result)
		}
		content := result["content"].([]any)[0].(map[string]any)
		if !strings.Contains(content["text"].(string), c.wantNamed) {
			t.Fatalf("preflight %s: want message to name %q, got %q", c.preflight, c.wantNamed, content["text"])
		}
	}
}

func TestToolsListIncludesExplore(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":11,"method":"tools/list"}`))
	tools := decode(t, resp).Result.(map[string]any)["tools"].([]any)
	names := map[string]bool{}
	for _, tl := range tools {
		names[tl.(map[string]any)["name"].(string)] = true
	}
	if !names[exploreToolName] {
		t.Fatalf("want explore_relationships listed, got %v", names)
	}
}

func TestExploreRelationshipsPassesArgs(t *testing.T) {
	ex := &stubExplorer{results: []ExploreResult{{EntityName: "Alex", EntityType: "person", DocumentIDs: []string{"d1"}}}}
	srv := newTestServerWithExplorer(ex)
	resp, _, err := srv.Handle(context.Background(), `{"sub":"bob"}`,
		[]byte(`{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"explore_relationships","arguments":{"seed":"Growdog","max_hops":2}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if ex.gotArgs.claims != `{"sub":"bob"}` || ex.gotArgs.seed != "Growdog" || ex.gotArgs.maxHops != 2 {
		t.Fatalf("args not threaded: %+v", ex.gotArgs)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != false {
		t.Fatalf("want isError false, got %v", result["isError"])
	}
}

func TestExploreRelationshipsRequiresSeed(t *testing.T) {
	srv := newTestServerWithExplorer(&stubExplorer{})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":13,"method":"tools/call","params":{"name":"explore_relationships","arguments":{}}}`))
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true for missing seed, got %v", result)
	}
}

func TestExploreRelationshipsUnavailableWhenNil(t *testing.T) {
	srv := newTestServer(&stubSearcher{}) // explore is nil here
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":14,"method":"tools/call","params":{"name":"explore_relationships","arguments":{"seed":"x"}}}`))
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true when explore is not configured, got %v", result)
	}
}

func TestExpiringKnowledgePassesArgsAndDefaultsDays(t *testing.T) {
	e := &stubExpiry{docs: []ExpiringDocument{
		{DocumentID: "d1", Title: "SOP", ValidUntil: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)},
	}}
	srv := newTestServerWithExpiry(e)
	resp, _, err := srv.Handle(context.Background(), `{"sub":"alice"}`,
		[]byte(`{"jsonrpc":"2.0","id":20,"method":"tools/call","params":{"name":"expiring_knowledge","arguments":{}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if e.gotArgs.claims != `{"sub":"alice"}` || e.gotArgs.days != expiringDefaultDays {
		t.Fatalf("want default days=%d threaded, got: %+v", expiringDefaultDays, e.gotArgs)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != false {
		t.Fatalf("want isError false, got %v", result)
	}
	structured := result["structuredContent"].(map[string]any)
	if structured["days"] != float64(expiringDefaultDays) {
		t.Fatalf("want days echoed in structuredContent, got %v", structured["days"])
	}
}

func TestExpiringKnowledgeClampsDaysToMax(t *testing.T) {
	e := &stubExpiry{}
	srv := newTestServerWithExpiry(e)
	_, _, err := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":21,"method":"tools/call","params":{"name":"expiring_knowledge","arguments":{"days":999999}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if e.gotArgs.days != expiringMaxDays {
		t.Fatalf("want days clamped to %d, got %d", expiringMaxDays, e.gotArgs.days)
	}
}

func TestExpiringKnowledgeUnavailableWhenNil(t *testing.T) {
	srv := newTestServer(&stubSearcher{}) // expiry is nil here
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":22,"method":"tools/call","params":{"name":"expiring_knowledge","arguments":{}}}`))
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true when expiry checking is not configured, got %v", result)
	}
}

func TestToolsListIncludesExpiringKnowledge(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":23,"method":"tools/list"}`))
	tools := decode(t, resp).Result.(map[string]any)["tools"].([]any)
	names := map[string]bool{}
	for _, tl := range tools {
		names[tl.(map[string]any)["name"].(string)] = true
	}
	if !names[expiringToolName] {
		t.Fatalf("want expiring_knowledge listed, got %v", names)
	}
}

func TestToolsListIncludesUpdateAndDelete(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":16,"method":"tools/list"}`))
	tools := decode(t, resp).Result.(map[string]any)["tools"].([]any)
	names := map[string]bool{}
	for _, tl := range tools {
		names[tl.(map[string]any)["name"].(string)] = true
	}
	if !names[updateToolName] || !names[deleteToolName] {
		t.Fatalf("want update_knowledge and delete_knowledge listed, got %v", names)
	}
}

func TestUpdateKnowledgePassesArgs(t *testing.T) {
	up := &stubUpdater{chunkCount: 3}
	srv := newTestServerWithUpdater(up)
	resp, _, err := srv.Handle(context.Background(), `{"sub":"bob"}`,
		[]byte(`{"jsonrpc":"2.0","id":17,"method":"tools/call","params":{"name":"update_knowledge","arguments":{
			"document_id":"doc-1","title":"corrected title","text":"corrected body",
			"chunks":["corrected body"],
			"entities":[{"id":"e1","name":"Example GmbH","type":"company"}],"relations":[],
			"preflight":{"user_confirmed":true,"sources_fully_extracted":true,"chunking_reviewed":true}
		}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if up.gotArgs.claims != `{"sub":"bob"}` || up.gotArgs.docID != "doc-1" ||
		up.gotArgs.title != "corrected title" || up.gotArgs.text != "corrected body" ||
		len(up.gotArgs.entities) != 1 {
		t.Fatalf("args not threaded: %+v", up.gotArgs)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != false {
		t.Fatalf("want isError false, got %v", result["isError"])
	}
}

// TestUpdateKnowledgeSurfacesGraphFailure mirrors
// TestAddKnowledgeSurfacesGraphFailure for update_knowledge — the same
// visibility gap existed on the edit path, and
// the message additionally reassures the caller that old graph data was
// kept, not wiped (see ingest.Service.Update's replaceExisting fix).
func TestUpdateKnowledgeSurfacesGraphFailure(t *testing.T) {
	up := &stubUpdater{chunkCount: 3, graphStatus: GraphEnrichmentStatus{Status: "failed", Detail: "graph database unreachable"}}
	srv := newTestServerWithUpdater(up)
	resp, _, err := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":19,"method":"tools/call","params":{"name":"update_knowledge","arguments":{"document_id":"doc-1","title":"T","text":"body","chunks":["body"],"entities":[],"relations":[],"preflight":{"user_confirmed":true,"sources_fully_extracted":true,"chunking_reviewed":true}}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	result := decode(t, resp).Result.(map[string]any)
	content := result["content"].([]any)[0].(map[string]any)
	text := content["text"].(string)
	if !strings.Contains(text, "Graph enrichment failed") || !strings.Contains(text, "graph database unreachable") {
		t.Fatalf("want the graph failure visible in the response text, got %q", text)
	}
	sc := result["structuredContent"].(map[string]any)
	if sc["graph_status"] != "failed" {
		t.Fatalf("want structuredContent.graph_status = failed, got %v", sc["graph_status"])
	}
}

func TestUpdateKnowledgeRequiresDocumentIDTitleAndText(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":18,"method":"tools/call","params":{"name":"update_knowledge","arguments":{"title":"only title"}}}`))
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true for missing document_id/text, got %v", result)
	}
}

func TestUpdateKnowledgeSurfacesError(t *testing.T) {
	up := &stubUpdater{err: errors.New("only the document's creator or an admin/supervisor may update it")}
	srv := newTestServerWithUpdater(up)
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":19,"method":"tools/call","params":{"name":"update_knowledge","arguments":{"document_id":"doc-1","title":"T","text":"b","chunks":["b"],"entities":[],"relations":[],"preflight":{"user_confirmed":true,"sources_fully_extracted":true,"chunking_reviewed":true}}}}`))
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true, got %v", result)
	}
}

// TestUpdateKnowledgeRequiresEntitiesAndRelations mirrors
// TestAddKnowledgeRequiresEntitiesAndRelations for update_knowledge — same
// rule, same rationale.
func TestUpdateKnowledgeRequiresEntitiesAndRelations(t *testing.T) {
	cases := []string{
		`{"document_id":"doc-1","title":"T","text":"body","chunks":["body"]}`,
		`{"document_id":"doc-1","title":"T","text":"body","chunks":["body"],"entities":[]}`,
		`{"document_id":"doc-1","title":"T","text":"body","chunks":["body"],"relations":[]}`,
	}
	for _, args := range cases {
		up := &stubUpdater{chunkCount: 1}
		srv := newTestServerWithUpdater(up)
		resp, _, err := srv.Handle(context.Background(), "{}",
			[]byte(`{"jsonrpc":"2.0","id":22,"method":"tools/call","params":{"name":"update_knowledge","arguments":`+args+`}}`))
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		result := decode(t, resp).Result.(map[string]any)
		if result["isError"] != true {
			t.Fatalf("args %s: want isError true when entities/relations omitted, got %v", args, result)
		}
		content := result["content"].([]any)[0].(map[string]any)
		if !strings.Contains(content["text"].(string), "entities and relations are required") {
			t.Fatalf("args %s: want a clear reminder message, got %q", args, content["text"])
		}
	}
}

// TestUpdateKnowledgeRequiresChunks mirrors TestAddKnowledgeRequiresChunks for
// update_knowledge — same rule, same rationale.
func TestUpdateKnowledgeRequiresChunks(t *testing.T) {
	up := &stubUpdater{chunkCount: 1}
	srv := newTestServerWithUpdater(up)
	resp, _, err := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":52,"method":"tools/call","params":{"name":"update_knowledge","arguments":{"document_id":"doc-1","title":"T","text":"body","entities":[],"relations":[]}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true when chunks omitted, got %v", result)
	}
	content := result["content"].([]any)[0].(map[string]any)
	if !strings.Contains(content["text"].(string), "no chunk split") {
		t.Fatalf("want a clear reminder message, got %q", content["text"])
	}
}

// TestUpdateKnowledgeRequiresPreflight mirrors TestAddKnowledgeRequiresPreflight
// for update_knowledge — same rule, same rationale.
func TestUpdateKnowledgeRequiresPreflight(t *testing.T) {
	up := &stubUpdater{chunkCount: 1}
	srv := newTestServerWithUpdater(up)
	resp, _, err := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":55,"method":"tools/call","params":{"name":"update_knowledge","arguments":{"document_id":"doc-1","title":"T","text":"body","chunks":["body"],"entities":[],"relations":[]}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true when preflight omitted, got %v", result)
	}
	content := result["content"].([]any)[0].(map[string]any)
	if !strings.Contains(content["text"].(string), "preflight is required") {
		t.Fatalf("want a clear reminder message, got %q", content["text"])
	}
}

// TestUpdateKnowledgeRequiresPreflightAllTrue mirrors
// TestAddKnowledgeRequiresPreflightAllTrue for update_knowledge.
func TestUpdateKnowledgeRequiresPreflightAllTrue(t *testing.T) {
	up := &stubUpdater{chunkCount: 1}
	srv := newTestServerWithUpdater(up)
	args := `{"document_id":"doc-1","title":"T","text":"body","chunks":["body"],"entities":[],"relations":[],"preflight":{"user_confirmed":false,"sources_fully_extracted":true,"chunking_reviewed":true}}`
	resp, _, err := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":56,"method":"tools/call","params":{"name":"update_knowledge","arguments":`+args+`}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true, got %v", result)
	}
	content := result["content"].([]any)[0].(map[string]any)
	if !strings.Contains(content["text"].(string), "user_confirmed") {
		t.Fatalf("want message to name user_confirmed, got %q", content["text"])
	}
}

func TestUpdateKnowledgeUnavailableWhenNil(t *testing.T) {
	srv := NewServer(&stubSearcher{}, &stubIngester{}, nil, &stubDeleter{}, &stubGroups{}, nil, nil, &stubAttachments{}, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":20,"method":"tools/call","params":{"name":"update_knowledge","arguments":{"document_id":"d","title":"T","text":"b"}}}`))
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true when update is not configured, got %v", result)
	}
}

func TestDeleteKnowledgePassesArgs(t *testing.T) {
	del := &stubDeleter{}
	srv := newTestServerWithDeleter(del)
	resp, _, err := srv.Handle(context.Background(), `{"sub":"bob"}`,
		[]byte(`{"jsonrpc":"2.0","id":21,"method":"tools/call","params":{"name":"delete_knowledge","arguments":{"document_id":"doc-1"}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if del.gotArgs.claims != `{"sub":"bob"}` || del.gotArgs.docID != "doc-1" {
		t.Fatalf("args not threaded: %+v", del.gotArgs)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != false {
		t.Fatalf("want isError false, got %v", result["isError"])
	}
}

func TestDeleteKnowledgeRequiresDocumentID(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":22,"method":"tools/call","params":{"name":"delete_knowledge","arguments":{}}}`))
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true for missing document_id, got %v", result)
	}
}

func TestDeleteKnowledgeSurfacesError(t *testing.T) {
	del := &stubDeleter{err: errors.New("no such document, or you cannot see it")}
	srv := newTestServerWithDeleter(del)
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":23,"method":"tools/call","params":{"name":"delete_knowledge","arguments":{"document_id":"doc-1"}}}`))
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true, got %v", result)
	}
}

func TestDeleteKnowledgeUnavailableWhenNil(t *testing.T) {
	srv := NewServer(&stubSearcher{}, &stubIngester{}, &stubUpdater{}, nil, &stubGroups{}, nil, nil, &stubAttachments{}, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":24,"method":"tools/call","params":{"name":"delete_knowledge","arguments":{"document_id":"d"}}}`))
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true when delete is not configured, got %v", result)
	}
}

func TestListGroupsPassesClaims(t *testing.T) {
	g := &stubGroups{groups: []Group{{ID: "g1", Name: "Controlling", MemberCount: 3}}}
	srv := newTestServerWithGroups(g)
	resp, _, err := srv.Handle(context.Background(), `{"sub":"bob"}`,
		[]byte(`{"jsonrpc":"2.0","id":28,"method":"tools/call","params":{"name":"list_groups","arguments":{}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if g.gotArgs.claims != `{"sub":"bob"}` {
		t.Fatalf("claims not threaded: %+v", g.gotArgs)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != false {
		t.Fatalf("want isError false, got %v", result["isError"])
	}
}

func TestCreateGroupPassesArgs(t *testing.T) {
	g := &stubGroups{group: Group{ID: "g1", Name: "Marketing"}}
	srv := newTestServerWithGroups(g)
	resp, _, err := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":29,"method":"tools/call","params":{"name":"create_group","arguments":{"name":"Marketing","description":"d"}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if g.gotArgs.name != "Marketing" || g.gotArgs.description != "d" {
		t.Fatalf("args not threaded: %+v", g.gotArgs)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != false {
		t.Fatalf("want isError false, got %v", result["isError"])
	}
}

func TestCreateGroupRequiresName(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":30,"method":"tools/call","params":{"name":"create_group","arguments":{}}}`))
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true for missing name, got %v", result)
	}
}

func TestRenameGroupPassesArgs(t *testing.T) {
	g := &stubGroups{group: Group{ID: "g1", Name: "New Name"}}
	srv := newTestServerWithGroups(g)
	resp, _, err := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":31,"method":"tools/call","params":{"name":"rename_group","arguments":{"group":"Old Name","name":"New Name"}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if g.gotArgs.group != "Old Name" || g.gotArgs.name != "New Name" {
		t.Fatalf("args not threaded: %+v", g.gotArgs)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != false {
		t.Fatalf("want isError false, got %v", result["isError"])
	}
}

func TestRenameGroupRequiresGroupAndName(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":32,"method":"tools/call","params":{"name":"rename_group","arguments":{"group":"x"}}}`))
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true for missing name, got %v", result)
	}
}

func TestDeleteGroupPassesArgs(t *testing.T) {
	g := &stubGroups{}
	srv := newTestServerWithGroups(g)
	resp, _, err := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":33,"method":"tools/call","params":{"name":"delete_group","arguments":{"group":"Marketing"}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if g.gotArgs.group != "Marketing" {
		t.Fatalf("args not threaded: %+v", g.gotArgs)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != false {
		t.Fatalf("want isError false, got %v", result["isError"])
	}
}

func TestDeleteGroupRequiresGroup(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":34,"method":"tools/call","params":{"name":"delete_group","arguments":{}}}`))
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true for missing group, got %v", result)
	}
}

func TestAddGroupMemberPassesArgs(t *testing.T) {
	g := &stubGroups{}
	srv := newTestServerWithGroups(g)
	resp, _, err := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":35,"method":"tools/call","params":{"name":"add_group_member","arguments":{"group":"Marketing","user":"bob"}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if g.gotArgs.group != "Marketing" || g.gotArgs.user != "bob" {
		t.Fatalf("args not threaded: %+v", g.gotArgs)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != false {
		t.Fatalf("want isError false, got %v", result["isError"])
	}
}

func TestAddGroupMemberRequiresGroupAndUser(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":36,"method":"tools/call","params":{"name":"add_group_member","arguments":{"group":"x"}}}`))
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true for missing user, got %v", result)
	}
}

func TestRemoveGroupMemberPassesArgs(t *testing.T) {
	g := &stubGroups{}
	srv := newTestServerWithGroups(g)
	resp, _, err := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":37,"method":"tools/call","params":{"name":"remove_group_member","arguments":{"group":"Marketing","user":"bob"}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if g.gotArgs.group != "Marketing" || g.gotArgs.user != "bob" {
		t.Fatalf("args not threaded: %+v", g.gotArgs)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != false {
		t.Fatalf("want isError false, got %v", result["isError"])
	}
}

func TestGroupToolsUnavailableWhenNil(t *testing.T) {
	srv := NewServer(&stubSearcher{}, &stubIngester{}, &stubUpdater{}, &stubDeleter{}, nil, nil, nil, &stubAttachments{}, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for _, name := range []string{"list_groups", "create_group", "rename_group", "delete_group", "add_group_member", "remove_group_member"} {
		resp, _, _ := srv.Handle(context.Background(), "{}",
			[]byte(`{"jsonrpc":"2.0","id":38,"method":"tools/call","params":{"name":"`+name+`","arguments":{"group":"g","user":"u","name":"n"}}}`))
		result := decode(t, resp).Result.(map[string]any)
		if result["isError"] != true {
			t.Fatalf("%s: want isError true when groups is not configured, got %v", name, result)
		}
	}
}

func TestToolsListIncludesAttachmentTools(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":39,"method":"tools/list"}`))
	tools := decode(t, resp).Result.(map[string]any)["tools"].([]any)
	names := map[string]bool{}
	for _, tl := range tools {
		names[tl.(map[string]any)["name"].(string)] = true
	}
	if !names[uploadAttachmentToolName] || !names[listAttachmentsToolName] || !names[deleteAttachmentToolName] {
		t.Fatalf("want all three attachment tools listed, got %v", names)
	}
}

func TestUploadAttachmentPassesArgsAndDecodesBase64(t *testing.T) {
	at := &stubAttachments{info: AttachmentInfo{ID: "att-1", DocumentID: "doc-1", Filename: "paper.pdf", SizeBytes: 5}}
	srv := newTestServerWithAttachments(at)
	resp, _, err := srv.Handle(context.Background(), `{"sub":"bob"}`,
		[]byte(`{"jsonrpc":"2.0","id":40,"method":"tools/call","params":{"name":"upload_attachment","arguments":{"document_id":"doc-1","filename":"paper.pdf","content_type":"application/pdf","data_base64":"aGVsbG8="}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if at.gotArgs.claims != `{"sub":"bob"}` || at.gotArgs.docID != "doc-1" ||
		at.gotArgs.filename != "paper.pdf" || at.gotArgs.contentType != "application/pdf" ||
		string(at.gotArgs.data) != "hello" {
		t.Fatalf("args not threaded/decoded: %+v", at.gotArgs)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != false {
		t.Fatalf("want isError false, got %v", result["isError"])
	}
}

func TestUploadAttachmentDefaultsContentType(t *testing.T) {
	at := &stubAttachments{}
	srv := newTestServerWithAttachments(at)
	_, _, err := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":41,"method":"tools/call","params":{"name":"upload_attachment","arguments":{"document_id":"doc-1","filename":"f.bin","data_base64":"aGVsbG8="}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if at.gotArgs.contentType != "application/octet-stream" {
		t.Fatalf("want default content_type, got %q", at.gotArgs.contentType)
	}
}

func TestUploadAttachmentRequiresFields(t *testing.T) {
	srv := newTestServerWithAttachments(&stubAttachments{})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":42,"method":"tools/call","params":{"name":"upload_attachment","arguments":{"document_id":"doc-1"}}}`))
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true for missing filename/data_base64, got %v", result)
	}
}

func TestUploadAttachmentRejectsInvalidBase64(t *testing.T) {
	srv := newTestServerWithAttachments(&stubAttachments{})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":43,"method":"tools/call","params":{"name":"upload_attachment","arguments":{"document_id":"doc-1","filename":"f.bin","data_base64":"not-base64!!"}}}`))
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true for invalid base64, got %v", result)
	}
}

func TestUploadAttachmentUnavailableWhenNil(t *testing.T) {
	srv := NewServer(&stubSearcher{}, &stubIngester{}, &stubUpdater{}, &stubDeleter{}, &stubGroups{}, nil, nil, nil, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":45,"method":"tools/call","params":{"name":"upload_attachment","arguments":{"document_id":"d","filename":"f","data_base64":"aGVsbG8="}}}`))
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true when attachments is not configured, got %v", result)
	}
}

func TestListAttachmentsPassesArgs(t *testing.T) {
	at := &stubAttachments{list: []AttachmentInfo{{ID: "att-1", Filename: "paper.pdf"}}}
	srv := newTestServerWithAttachments(at)
	resp, _, err := srv.Handle(context.Background(), `{"sub":"bob"}`,
		[]byte(`{"jsonrpc":"2.0","id":46,"method":"tools/call","params":{"name":"list_attachments","arguments":{"document_id":"doc-1"}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if at.gotArgs.claims != `{"sub":"bob"}` || at.gotArgs.docID != "doc-1" {
		t.Fatalf("args not threaded: %+v", at.gotArgs)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != false {
		t.Fatalf("want isError false, got %v", result["isError"])
	}
}

func TestListAttachmentsRequiresDocumentID(t *testing.T) {
	srv := newTestServerWithAttachments(&stubAttachments{})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":47,"method":"tools/call","params":{"name":"list_attachments","arguments":{}}}`))
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true for missing document_id, got %v", result)
	}
}

func TestDeleteAttachmentPassesArgs(t *testing.T) {
	at := &stubAttachments{}
	srv := newTestServerWithAttachments(at)
	resp, _, err := srv.Handle(context.Background(), `{"sub":"bob"}`,
		[]byte(`{"jsonrpc":"2.0","id":48,"method":"tools/call","params":{"name":"delete_attachment","arguments":{"attachment_id":"att-1"}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if at.gotArgs.claims != `{"sub":"bob"}` || at.gotArgs.attachmentID != "att-1" {
		t.Fatalf("args not threaded: %+v", at.gotArgs)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != false {
		t.Fatalf("want isError false, got %v", result["isError"])
	}
}

func TestDeleteAttachmentRequiresAttachmentID(t *testing.T) {
	srv := newTestServerWithAttachments(&stubAttachments{})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":49,"method":"tools/call","params":{"name":"delete_attachment","arguments":{}}}`))
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true for missing attachment_id, got %v", result)
	}
}

func TestDeleteAttachmentSurfacesError(t *testing.T) {
	at := &stubAttachments{err: errors.New("no such attachment, or you cannot see it")}
	srv := newTestServerWithAttachments(at)
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":50,"method":"tools/call","params":{"name":"delete_attachment","arguments":{"attachment_id":"att-1"}}}`))
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want isError true, got %v", result)
	}
}

func callPurge(t *testing.T, srv *Server, args string) map[string]any {
	t.Helper()
	resp, _, err := srv.Handle(context.Background(), `{"sub":"admin"}`,
		[]byte(`{"jsonrpc":"2.0","id":30,"method":"tools/call","params":{"name":"purge_document_versions","arguments":`+args+`}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	return decode(t, resp).Result.(map[string]any)
}

func TestPurgeDocumentVersionsRanges(t *testing.T) {
	cases := []struct {
		name             string
		args             string
		wantFrom, wantTo *int
	}{
		{"all", `{"document_id":"d1"}`, nil, nil},
		{"one version", `{"document_id":"d1","version":3}`, ptr(3), ptr(3)},
		{"up to", `{"document_id":"d1","up_to_version":2}`, nil, ptr(2)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			del := &stubDeleter{purged: 1}
			result := callPurge(t, newTestServerWithDeleter(del), c.args)
			if result["isError"] != false {
				t.Fatalf("want isError false, got %v", result)
			}
			if del.purge.docID != "d1" || !equalIntPtr(del.purge.from, c.wantFrom) || !equalIntPtr(del.purge.to, c.wantTo) {
				t.Fatalf("range = %+v, want from %v to %v", del.purge, c.wantFrom, c.wantTo)
			}
		})
	}
}

func TestPurgeDocumentVersionsRejectsBadInput(t *testing.T) {
	for name, args := range map[string]string{
		"no document":    `{}`,
		"both selectors": `{"document_id":"d1","version":1,"up_to_version":2}`,
		"version zero":   `{"document_id":"d1","version":0}`,
		"negative up_to": `{"document_id":"d1","up_to_version":-1}`,
	} {
		t.Run(name, func(t *testing.T) {
			del := &stubDeleter{purged: 1}
			result := callPurge(t, newTestServerWithDeleter(del), args)
			if result["isError"] != true || del.purge.docID != "" {
				t.Fatalf("want isError true and no purge, got %v (%+v)", result, del.purge)
			}
		})
	}
}

func TestPurgeDocumentVersionsSingleMissingVersionIsAnError(t *testing.T) {
	result := callPurge(t, newTestServerWithDeleter(&stubDeleter{purged: 0}), `{"document_id":"d1","version":9}`)
	if result["isError"] != true {
		t.Fatalf("want isError true, got %v", result)
	}
	// Purging a range that holds nothing is fine.
	result = callPurge(t, newTestServerWithDeleter(&stubDeleter{purged: 0}), `{"document_id":"d1"}`)
	if result["isError"] != false {
		t.Fatalf("want isError false for an empty range, got %v", result)
	}
}

func TestPurgeDocumentVersionsSurfacesError(t *testing.T) {
	result := callPurge(t, newTestServerWithDeleter(&stubDeleter{err: errors.New("only an admin/supervisor may purge archived versions")}), `{"document_id":"d1"}`)
	if result["isError"] != true {
		t.Fatalf("want isError true, got %v", result)
	}
}

func ptr(n int) *int { return &n }

func equalIntPtr(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func (u *stubUpdater) SetValidity(_ context.Context, _, docID string, change docvalidity.Change) (docvalidity.Result, error) {
	u.validity.calls++
	u.validity.docID = docID
	u.validity.change = change
	return u.validity.result, u.validity.err
}

func (u *stubUpdater) ApproveDocument(_ context.Context, _, docID string) (string, error) {
	u.approval.approved = append(u.approval.approved, docID)
	return "Titel", u.approval.err
}

func (u *stubUpdater) RejectDocument(_ context.Context, _, docID, reason string) (string, error) {
	u.approval.rejected = append(u.approval.rejected, docID+": "+reason)
	return "Titel", u.approval.err
}

func (g *stubGroups) ListUsers(_ context.Context, _ string) ([]UserInfo, error) {
	return g.users, g.err
}

func (g *stubGroups) ListGroupMembers(_ context.Context, _, groupRef string) ([]GroupMember, error) {
	g.membersOf = groupRef
	return g.members, g.err
}

func (u *stubUpdater) ListVersions(_ context.Context, _, docID string) ([]VersionInfo, error) {
	u.versions.docID = docID
	return u.versions.list, u.versions.err
}

func (u *stubUpdater) ReadVersion(_ context.Context, _, docID string, n int) (VersionContent, error) {
	u.versions.docID, u.versions.number = docID, n
	return u.versions.content, u.versions.err
}

func (u *stubUpdater) RestoreVersion(_ context.Context, _, docID string, n int) (int, string, error) {
	u.versions.docID, u.versions.number, u.versions.restored = docID, n, true
	return 3, "pending", u.versions.err
}

// A seed the graph refuses is the caller's to fix: the model gets the reason,
// not "internal error".
func TestExploreRelationshipsRejectedSeedIsExplained(t *testing.T) {
	ex := &stubExplorer{err: fmt.Errorf("%w: use a more specific name", ErrExploreRejected)}
	srv := newTestServerWithExplorer(ex)
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":15,"method":"tools/call","params":{"name":"explore_relationships","arguments":{"seed":"abc"}}}`))
	result := decode(t, resp).Result.(map[string]any)
	text := result["content"].([]any)[0].(map[string]any)["text"].(string)
	if result["isError"] != true || text != "use a more specific name" {
		t.Fatalf("got isError=%v text=%q", result["isError"], text)
	}
}

func (d *stubDeleter) ListTrash(context.Context, string) ([]TrashedDocument, error) {
	return nil, d.err
}

func (d *stubDeleter) RestoreDocument(_ context.Context, _, _ string) error { return d.err }

func (d *stubDeleter) PurgeDocument(_ context.Context, _, _ string) error { return d.err }
