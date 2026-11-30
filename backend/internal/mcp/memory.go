package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Working memory for agents: private notes per project that an agent keeps
// without asking the user, unlike documents, which need chunks, entities, a
// department and the user's consent. Only the account that wrote an entry sees it,
// administrators included (RLS, migration 0056). Never in search_knowledge, the
// curator, the search statistics or the graph.
const (
	rememberToolName      = "remember"
	recallToolName        = "recall"
	forgetToolName        = "forget"
	listMemoryToolName    = "list_memory"
	promoteMemoryToolName = "promote_memory"
)

// memoryTextPreview is how much of an entry list_memory shows; recall shows all.
const memoryTextPreview = 160

// MemoryEntry is one note as the memory tools report it (mirrors memory.Entry, kept
// as this package's own type for the same reason as the other capability types).
type MemoryEntry struct {
	ID             string     `json:"id"`
	Project        string     `json:"project"`
	Text           string     `json:"text"`
	Tags           []string   `json:"tags"`
	CreatedAt      time.Time  `json:"created_at"`
	LastRecalledAt *time.Time `json:"last_recalled_at,omitempty"`
	ExpiresAt      time.Time  `json:"expires_at"`
}

// Memory is the capability behind the memory tools (internal/memory through the
// httpapi adapter). Every method runs under the caller's own RLS context; an error's
// text is safe to show the model (the adapter replaces internal errors).
type Memory interface {
	Remember(ctx context.Context, claimsJSON, project, text string, tags []string) (MemoryEntry, error)
	// Recall extends the expiry of every entry it returns.
	Recall(ctx context.Context, claimsJSON, project, query string, limit int) ([]MemoryEntry, error)
	// Get reads one entry without extending it.
	Get(ctx context.Context, claimsJSON, id string) (MemoryEntry, error)
	Forget(ctx context.Context, claimsJSON, id string) error
	// List returns one page, newest first, and the total; project "" = all.
	List(ctx context.Context, claimsJSON, project string, limit int) ([]MemoryEntry, int, error)
	// TTLDays is how long an entry lives after it was written or last recalled.
	TTLDays() int
}

// SetMemory adds the memory tools' backing store to the server.
func (s *Server) SetMemory(m Memory) { s.memory = m }

func memoryToolDefinitions() []any {
	idField := map[string]any{"type": "string", "description": "The entry's id, as remember, recall or list_memory returned it."}
	projectField := map[string]any{"type": "string", "description": "The project key, a short free text such as the ticket prefix or repository name (e.g. \"TK\"); matched ignoring case. Use the same key in every session."}
	return []any{
		map[string]any{
			"name":  rememberToolName,
			"title": "Remember (private working memory)",
			"description": "Stores a short private note for a project in YOUR working memory: a decision taken, an open thread, an assumption, a preference the user stated, where you left off. " +
				"Unlike add_knowledge it needs no preflight, no user consent, no department, no chunks or entities — save on your own judgement whenever something should survive into your next session. " +
				"Only your own account can ever read it (administrators cannot); it never appears in search_knowledge or for anyone else. " +
				"One point per note, at most 4000 characters; secrets (tokens, passwords, keys) are masked before storing. An entry expires after a period without use (default 30 days; each recall that returns it extends it). " +
				"When a note should become shared, lasting knowledge, turn it into a document with promote_memory.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project": projectField,
					"text":    map[string]any{"type": "string", "description": "The note, self-contained (your next session will not have this context): e.g. \"Decided: memory entries are invisible to admins (privacy).\""},
					"tags": map[string]any{
						"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 10,
						"description": "Optional. Up to 10 short tags, e.g. decision, open, assumption; they are searched by recall like the text.",
					},
				},
				"required": []string{"project", "text"},
			},
		},
		map[string]any{
			"name":  recallToolName,
			"title": "Recall from working memory",
			"description": "Reads your own notes for a project. Call recall(project) at the start of a session to pick up decisions, open threads and assumptions from earlier ones. " +
				"Without query: the newest first. With query: full-text match on any of its words (prefixes too), best and most recent first. " +
				"Every entry returned stays for another full period (its expiry is extended). Only your own entries; never other accounts'.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project": projectField,
					"query":   map[string]any{"type": "string", "description": "Optional. Words to look for in the notes and their tags."},
					"limit":   map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "description": "Optional. How many entries (default 20)."},
				},
				"required": []string{"project"},
			},
		},
		map[string]any{
			"name":        forgetToolName,
			"title":       "Forget a memory entry",
			"description": "Deletes one of your memory entries for good (no trash, no undo): when it is wrong, done with, or superseded. Write the corrected note with remember.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{"id": idField},
				"required":   []string{"id"},
			},
		},
		map[string]any{
			"name":  listMemoryToolName,
			"title": "List working memory",
			"description": "Lists your memory entries, newest first, with id, project, age, expiry, tags and the start of the text — of one project, or of all your projects. " +
				"Does not extend any entry (recall does). Use it to tidy up: forget what is stale, promote_memory what should be shared.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project": map[string]any{"type": "string", "description": "Optional. Only this project (ignoring case); all projects when left out."},
					"limit":   map[string]any{"type": "integer", "minimum": 1, "maximum": 500, "description": "Optional. How many entries (default 100); total says how many there are."},
				},
			},
		},
		promoteMemoryToolDefinition(),
	}
}

// promoteMemoryToolDefinition is add_knowledge's definition plus the entry's id: a
// promotion IS an add_knowledge (same arguments, same checks, same preflight with the
// user's consent, same audit), followed by forgetting the entry.
func promoteMemoryToolDefinition() map[string]any {
	def := ingestToolDefinition()
	schema := def["inputSchema"].(map[string]any)
	props := schema["properties"].(map[string]any)
	props["id"] = map[string]any{"type": "string", "description": "The memory entry to promote (from recall or list_memory). It is deleted once the document is stored."}
	// One entry becomes one document: add_knowledge's batch form does not apply here.
	delete(props, "documents")
	schema["required"] = []string{"id", "title", "departments", "entities", "relations", "preflight"}
	def["name"] = promoteMemoryToolName
	def["title"] = "Promote a memory entry to a document"
	def["description"] = "Turns one of your private memory entries into a real, shared document and then deletes the entry. " +
		"Takes exactly the arguments of add_knowledge plus id, and goes through add_knowledge unchanged: write a proper document from the note (title, text, departments, chunks, entities, relations), " +
		"get the user's go-ahead to a short summary, as add_knowledge says (preflight). If the document cannot be stored, the entry stays. " +
		"add_knowledge's rules, for reference: " + def["description"].(string)
	return def
}

// callMemory dispatches the memory tools; one case in toolsCall keeps mcp.go's switch
// short.
func (s *Server) callMemory(ctx context.Context, claimsJSON, name string, args json.RawMessage) (map[string]any, *rpcError) {
	switch name {
	case rememberToolName:
		return s.callRemember(ctx, claimsJSON, args)
	case recallToolName:
		return s.callRecall(ctx, claimsJSON, args)
	case forgetToolName:
		return s.callForget(ctx, claimsJSON, args)
	case listMemoryToolName:
		return s.callListMemory(ctx, claimsJSON, args)
	default:
		return s.callPromoteMemory(ctx, claimsJSON, args)
	}
}

func memoryUnavailable() map[string]any {
	return toolError("the working memory is not available on this server")
}

func (s *Server) callRemember(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.memory == nil {
		return memoryUnavailable(), nil
	}
	var a struct {
		Project string   `json:"project"`
		Text    string   `json:"text"`
		Tags    []string `json:"tags"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.Project) == "" || strings.TrimSpace(a.Text) == "" {
		return toolError("project and text are required"), nil
	}
	e, err := s.memory.Remember(ctx, claimsJSON, a.Project, a.Text, a.Tags)
	if err != nil {
		return toolError(err.Error()), nil
	}
	text := fmt.Sprintf("Remembered (id=%s, project %s, expires %s unless recalled).", e.ID, e.Project, e.ExpiresAt.UTC().Format("2006-01-02"))
	if e.Text != strings.TrimSpace(a.Text) {
		text += " Something that looked like a secret was masked."
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": text}},
		"structuredContent": map[string]any{"id": e.ID, "project": e.Project, "expires_at": e.ExpiresAt},
		"isError":           false,
	}, nil
}

func (s *Server) callRecall(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.memory == nil {
		return memoryUnavailable(), nil
	}
	var a struct {
		Project string `json:"project"`
		Query   string `json:"query"`
		Limit   int    `json:"limit"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.Project) == "" {
		return toolError("project is required"), nil
	}
	entries, err := s.memory.Recall(ctx, claimsJSON, a.Project, a.Query, a.Limit)
	if err != nil {
		return toolError(err.Error()), nil
	}
	var b strings.Builder
	switch {
	case len(entries) == 0 && strings.TrimSpace(a.Query) != "":
		fmt.Fprintf(&b, "No memory entry of project %q matches %q.", a.Project, a.Query)
	case len(entries) == 0:
		fmt.Fprintf(&b, "No memory entries for project %q yet.", a.Project)
	default:
		fmt.Fprintf(&b, "%d memory entr%s for project %q (each now kept for another %d days):\n", len(entries), plural(len(entries), "y", "ies"), a.Project, s.memory.TTLDays())
		now := time.Now()
		for _, e := range entries {
			fmt.Fprintf(&b, "\n- id=%s, %s ago%s\n  %s\n", e.ID, age(now.Sub(e.CreatedAt)), tagSuffix(e.Tags), strings.ReplaceAll(e.Text, "\n", "\n  "))
		}
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": b.String()}},
		"structuredContent": map[string]any{"entries": entries},
		"isError":           false,
	}, nil
}

func (s *Server) callForget(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.memory == nil {
		return memoryUnavailable(), nil
	}
	id, msg := memoryID(args)
	if msg != "" {
		return toolError(msg), nil
	}
	if err := s.memory.Forget(ctx, claimsJSON, id); err != nil {
		return toolError(err.Error()), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": fmt.Sprintf("Forgotten (id=%s).", id)}},
		"structuredContent": map[string]any{"id": id, "deleted": true},
		"isError":           false,
	}, nil
}

func (s *Server) callListMemory(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.memory == nil {
		return memoryUnavailable(), nil
	}
	var a struct {
		Project string `json:"project"`
		Limit   int    `json:"limit"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
		}
	}
	entries, total, err := s.memory.List(ctx, claimsJSON, a.Project, a.Limit)
	if err != nil {
		return toolError(err.Error()), nil
	}
	var b strings.Builder
	if len(entries) == 0 {
		b.WriteString("No memory entries.")
	} else {
		fmt.Fprintf(&b, "%d of %d memory entr%s, newest first:\n", len(entries), total, plural(total, "y", "ies"))
		now := time.Now()
		for _, e := range entries {
			fmt.Fprintf(&b, "\n- id=%s, project %s, %s ago, expires in %s%s\n  %s\n",
				e.ID, e.Project, age(now.Sub(e.CreatedAt)), age(e.ExpiresAt.Sub(now)), tagSuffix(e.Tags), preview(e.Text))
		}
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": b.String()}},
		"structuredContent": map[string]any{"entries": entries, "total": total},
		"isError":           false,
	}, nil
}

// callPromoteMemory checks the entry exists (so a wrong id does not end in a stored
// document anyway), runs add_knowledge with the same arguments, and forgets the entry
// only once the document is stored.
func (s *Server) callPromoteMemory(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.memory == nil {
		return memoryUnavailable(), nil
	}
	id, msg := memoryID(args)
	if msg != "" {
		return toolError(msg), nil
	}
	if _, err := s.memory.Get(ctx, claimsJSON, id); err != nil {
		return toolError(err.Error()), nil
	}
	var batch struct {
		Documents json.RawMessage `json:"documents"`
	}
	if json.Unmarshal(args, &batch) == nil && len(batch.Documents) > 0 {
		return toolError("promote_memory turns one entry into one document: send its fields at the top level, not as documents"), nil
	}
	res, rerr := s.callIngest(ctx, claimsJSON, args)
	if rerr != nil || res["isError"] != false {
		if res != nil {
			appendText(res, " The memory entry was kept.")
		}
		return res, rerr
	}
	removed := true
	if err := s.memory.Forget(ctx, claimsJSON, id); err != nil {
		removed = false
		appendText(res, fmt.Sprintf(" The memory entry %s could not be removed (%v); forget it yourself.", id, err))
	} else {
		appendText(res, fmt.Sprintf(" Memory entry %s promoted and removed.", id))
	}
	if sc, ok := res["structuredContent"].(map[string]any); ok {
		sc["memory_id"] = id
		sc["memory_removed"] = removed
	}
	return res, nil
}

// memoryID reads and checks the id argument of forget and promote_memory.
func memoryID(args json.RawMessage) (string, string) {
	var a struct {
		ID string `json:"id"`
	}
	if len(args) > 0 && json.Unmarshal(args, &a) != nil {
		return "", "invalid arguments"
	}
	id := strings.TrimSpace(a.ID)
	if id == "" {
		return "", "id is required"
	}
	if !uuidPattern.MatchString(id) {
		return "", "id must be a memory entry id (UUID), as returned by remember, recall or list_memory"
	}
	return id, ""
}

// appendText adds a sentence to the first text content of a tool result.
func appendText(res map[string]any, more string) {
	content, ok := res["content"].([]any)
	if !ok || len(content) == 0 {
		return
	}
	if c, ok := content[0].(map[string]any); ok {
		if t, ok := c["text"].(string); ok {
			c["text"] = t + more
		}
	}
}

// age renders a duration the way a person reads a note's age: 5 min, 3 h, 12 d.
func age(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "under a minute"
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d/time.Minute))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h", int(d/time.Hour))
	default:
		return fmt.Sprintf("%d d", int(d/(24*time.Hour)))
	}
}

func tagSuffix(tags []string) string {
	if len(tags) == 0 {
		return ""
	}
	return " [" + strings.Join(tags, ", ") + "]"
}

func preview(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	r := []rune(text)
	if len(r) <= memoryTextPreview {
		return text
	}
	return string(r[:memoryTextPreview]) + "…"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
