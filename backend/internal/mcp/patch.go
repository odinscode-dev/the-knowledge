package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/odinscode-dev/the-knowledge/internal/chunk"
)

// patch_knowledge: change a document by chunk number instead of resending all
// of it. The server builds the new chunk list from the stored one (internal/ingest
// Patch), so the call carries only what changes.

const patchToolName = "patch_knowledge"

// ChunkEditArg is one edit as the agent sends it. Text is the new passage; it may hold
// several passages separated by marker lines (chunk.Marker), like add_knowledge.
type ChunkEditArg struct {
	Op    string `json:"op"`
	Chunk int    `json:"chunk"`
	Text  string `json:"text"`
}

// ChunkEdit is an edit resolved to passages, as the Patcher receives it.
type ChunkEdit struct {
	Op     string
	Chunk  int
	Chunks []string
}

// Patcher is the write capability patch_knowledge needs. An empty title or
// contentType keeps the stored one; nil entities/relations keep the document's graph
// links. The ingest adapter implements it next to Updater; a server whose updater does
// not offer it has no patch_knowledge.
type Patcher interface {
	PatchDocument(
		ctx context.Context,
		claimsJSON, docID, title, contentType string,
		edits []ChunkEdit,
		entities *[]GraphEntityArg,
		relations *[]GraphRelationArg,
	) (chunkCount int, status string, outcome WriteOutcome, err error)
}

func (s *Server) patcher() Patcher {
	p, _ := s.update.(Patcher)
	return p
}

func patchToolDefinition() map[string]any {
	entities, relations := graphFieldSchemas()
	entities["description"] = "Optional. Send entities AND relations together to replace this document's graph links (same rules as add_knowledge); leave both out to keep the stored ones — right for a typo fix or an added detail that names nothing new."
	relations["description"] = "Optional, together with entities — see there."
	return map[string]any{
		"name":  patchToolName,
		"title": "Patch knowledge",
		"description": "Changes part of an existing document by chunk number, without resending the rest — the fast way to fix a mistake, add a paragraph or drop an outdated passage. " +
			"Chunk numbers are those read_knowledge and search_knowledge show (\"chunk 3 of 12\"); every edit of one call refers to the document AS IT IS NOW, so the order of the edits does not matter. " +
			"Operations: replace (chunk N becomes text), insert (text goes before chunk N), delete (chunk N goes), append (text goes after the last chunk, no chunk number). " +
			"text is one passage, or several separated by a line consisting solely of " + chunkMarker + "; every resulting passage follows the rules of add_knowledge (one topic, size limit). " +
			"title/content_type: optional, the stored ones stay when left out. entities/relations: optional, see there. " +
			"Only the creator or an admin/supervisor may do this; the previous text is archived as a version like with update_knowledge, a rejected document goes back to waiting for approval, and only new or changed passages are embedded again. " +
			"preflight is REQUIRED, same rule as add_knowledge. A document that was split automatically (overlapping passages) cannot be patched: replace it once with update_knowledge, after that patches work.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"document_id": map[string]any{
					"type":        "string",
					"description": "The id of the document to change.",
				},
				"edits": map[string]any{
					"type":     "array",
					"minItems": 1,
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"op": map[string]any{
								"type": "string",
								"enum": []string{"replace", "insert", "delete", "append"},
							},
							"chunk": map[string]any{
								"type":        "integer",
								"minimum":     1,
								"description": "The chunk number in the document as it is now (replace, insert, delete). Leave out for append.",
							},
							"text": map[string]any{
								"type":        "string",
								"description": "The new passage(s) (replace, insert, append); several passages separated by a line consisting solely of " + chunkMarker + ". Leave out for delete.",
							},
						},
						"required": []string{"op"},
					},
					"description": "The changes, each referring to the chunk numbers of the stored document. At most one replace or delete per chunk.",
				},
				"title": map[string]any{
					"type":        "string",
					"description": "Optional. A new title; the stored one stays when left out.",
				},
				"content_type": map[string]any{
					"type":        "string",
					"description": "Optional. A new logical content type, e.g. \"text/markdown\"; the stored one stays when left out.",
				},
				"entities":  entities,
				"relations": relations,
				"preflight": preflightFieldSchema(),
			},
			"required": []string{"document_id", "edits", "preflight"},
		},
	}
}

// resolveEdits turns the edits as sent into passages. msg is a caller-facing error.
func resolveEdits(args []ChunkEditArg) ([]ChunkEdit, string) {
	if len(args) == 0 {
		return nil, "edits is required — at least one replace, insert, delete or append"
	}
	out := make([]ChunkEdit, len(args))
	for i, a := range args {
		e := ChunkEdit{Op: a.Op, Chunk: a.Chunk}
		if strings.TrimSpace(a.Text) != "" {
			if chunk.HasMarker(a.Text) {
				e.Chunks = chunk.SplitMarked(a.Text)
				for j, p := range e.Chunks {
					if strings.TrimSpace(p) == "" {
						return nil, fmt.Sprintf("edit %d: passage %d of its text is empty — remove the extra %s line", i+1, j+1, chunkMarker)
					}
				}
			} else {
				e.Chunks = []string{a.Text}
			}
		}
		out[i] = e
	}
	return out, ""
}

func (s *Server) callPatch(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	p := s.patcher()
	if p == nil {
		return toolError("patching knowledge is not available on this server"), nil
	}
	var a struct {
		DocumentID  string              `json:"document_id"`
		Edits       []ChunkEditArg      `json:"edits"`
		Title       string              `json:"title"`
		ContentType string              `json:"content_type"`
		Entities    *[]GraphEntityArg   `json:"entities"`
		Relations   *[]GraphRelationArg `json:"relations"`
		Preflight   *PreflightArg       `json:"preflight"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return argsError(err)
	}
	if strings.TrimSpace(a.DocumentID) == "" {
		return toolError("document_id is required"), nil
	}
	edits, msg := resolveEdits(a.Edits)
	if msg != "" {
		return toolError(msg), nil
	}
	if (a.Entities == nil) != (a.Relations == nil) {
		return toolError("send entities and relations together (to replace the graph links) or leave both out (to keep them)"), nil
	}
	if msg := preflightError(ctx, a.Preflight); msg != "" {
		return toolError(msg), nil
	}

	chunkCount, status, outcome, err := p.PatchDocument(ctx, claimsJSON, a.DocumentID, strings.TrimSpace(a.Title), a.ContentType, edits, a.Entities, a.Relations)
	if err != nil {
		return toolError(err.Error()), nil
	}
	graphStatus := outcome.Graph
	text := fmt.Sprintf("Document patched (document_id=%s, now %d passage(s), status=%s, index_status=%s).", a.DocumentID, chunkCount, status, outcome.IndexStatus)
	text += statusNote(status) + writeIndexNote(outcome.IndexStatus)
	if a.Entities == nil {
		text += " Graph links kept."
	}
	return map[string]any{
		"content": []any{map[string]any{"type": "text", "text": text}},
		"structuredContent": map[string]any{
			"document_id": a.DocumentID, "chunks": chunkCount, "status": status, "index_status": outcome.IndexStatus,
			"graph_status": graphStatus.Status, "graph_status_detail": graphStatus.Detail,
		},
		"isError": false,
	}, nil
}
