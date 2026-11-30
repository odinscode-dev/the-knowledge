package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/odinscode-dev/the-knowledge/internal/docvalidity"
	"github.com/odinscode-dev/the-knowledge/internal/source"
)

// Writing documents: add_knowledge (one or several), update_knowledge, delete_knowledge,
// the shared schemas of the write tools and the preflight.

// graphFieldSchemas returns the entities/relations input schema shared by
// add_knowledge and update_knowledge — identical shape, kept as one function
// so the two tool definitions cannot drift apart.
func graphFieldSchemas() (entities, relations map[string]any) {
	entities = map[string]any{
		"type": "array",
		"description": "REQUIRED (may be an empty array). Every person, company, contract, event, concept, component, " +
			"tool, etc. named in the text — extracted by you, the caller. To link THIS document to ANOTHER TK document " +
			"(e.g. a 'see also' / 'related' reference), add an entity with type \"document\" and name set to that " +
			"document's UUID: it is bound to the UUID, so the link survives even if that document is later retitled " +
			". If the text genuinely names nothing worth linking, pass [] — that is accepted " +
			"as a deliberate answer; omitting this field entirely is not.",
		"items": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id":   map[string]any{"type": "string", "description": "Short local id (e.g. e1, e2), reused in relations. Only needs to be unique within this one call. The id \"self\" is reserved — do not use it here."},
				"name": map[string]any{"type": "string", "description": "The name exactly as it appears in the text — do not translate or normalize it. For a type=\"document\" reference, this is the target document's UUID instead."},
				"type": map[string]any{"type": "string", "description": "Free-text kind, e.g. person, company, concept, component, decision, learning. The special value \"document\" marks a cross-reference to another TK document (name = its UUID)."},
			},
			"required": []string{"id", "name", "type"},
		},
	}
	relations = map[string]any{
		"type": "array",
		"description": "REQUIRED (may be an empty array). How the entities relate to each other, per the text. Use the " +
			"reserved id \"self\" as from/to to link THIS document itself to an entity (e.g. self --uses--> e1); \"self\" " +
			"is the document's own UUID-bound node. Pass [] if nothing relates.",
		"items": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"from": map[string]any{"type": "string", "description": "An id from entities, or \"self\" for this document."},
				"to":   map[string]any{"type": "string", "description": "An id from entities, or \"self\" for this document."},
				"type": map[string]any{"type": "string", "description": "Free-text relation, e.g. relates_to, depends_on, part_of, supersedes, resolved_by, motivated_by."},
			},
			"required": []string{"from", "to", "type"},
		},
	}
	return entities, relations
}

// chunksFieldSchema returns the chunks input schema shared by add_knowledge
// and update_knowledge: the calling agent — having
// actually read and understood the text — decides where to split it, one
// topic per chunk, instead of a mechanical fixed-size algorithm that cannot
// tell a table row from the unrelated paragraph after it. Two things are
// checked mechanically (chunk.ValidateChunks): concatenating the chunks, in
// order, with no separator, reproduces the given text exactly (catches a
// skipped, duplicated, or reworded section), and no single chunk exceeds
// maxChunkCharsDefault runes (a backstop against several topics sharing one
// chunk — NOT the embedding service's own, separate, much larger token
// limit). Neither check can judge whether the split points themselves are
// good, or whether a chunk under the limit still mixes several topics — that
// stays the calling agent's own judgment call, self-checked, not the
// server's.
//
// the split no longer has to be sent next to a full copy of the text. The
// descriptions recommend the shortest form, text with marker lines (resolveChunks);
// chunks alone, or both as before, stay valid.
func chunksFieldSchema() map[string]any {
	return map[string]any{
		"type": "array",
		"items": map[string]any{
			"type": "string",
		},
		"description": fmt.Sprintf(
			"Your own split of the document into passages, one topic per chunk — do not let a table row, an unrelated paragraph, and the start of a new section share one chunk; that dilutes the embedding and makes it a weaker search match for any of them. "+
				"Send the document ONCE: either text with a line consisting solely of %s between two passages (recommended, then leave chunks out), or chunks alone (then leave text out: the text is their concatenation). "+
				"If you do send both, concatenating all chunks, in order, with NO separator between them, must reproduce text EXACTLY, character for character (rejected otherwise). "+
				"A heading stays with the content under it; a list stays with the sentence introducing it. "+
				"Each chunk is capped at %d characters, and none may be empty (rejected otherwise, naming the offending chunk) — smaller than and independent of the embedding service's own token limit, this exists specifically so a single chunk cannot quietly hold several topics. "+
				"A topic longer than that becomes several SEQUENTIAL chunks (e.g. \"...continues below.\", \"...continued from above...\") rather than one oversized one — nothing here limits how many consecutive chunks one topic may span, only how large any single one of them may be.",
			chunkMarker, maxChunkCharsDefault,
		),
	}
}

// textFieldSchema is the text input of add_knowledge and update_knowledge.
func textFieldSchema(what string) map[string]any {
	return map[string]any{
		"type": "string",
		"description": fmt.Sprintf(
			"%s Recommended form: put a line consisting solely of %s wherever a new chunk (passage) starts, and leave chunks out — the marker lines are removed, they are not part of the stored text. "+
				"Example: \"## Setup\\nInstall it.\\n%s\\n## Use\\nRun it.\" stores two chunks. Without any marker line, text alone is rejected (a one-passage document goes as chunks: [\"...\"]). "+
				"Leave text out when you send chunks alone.",
			what, chunkMarker, chunkMarker,
		),
	}
}

// PreflightArg is the calling agent's own self-check, required on
// add_knowledge/update_knowledge/patch_knowledge — every
// field must be explicitly true, not merely present, or the call is rejected before
// it ever reaches Ingester/Updater. None of this is verifiable by the server (an agent
// can simply lie), same limitation as everything else that depends on a caller's
// honesty — see preflightFieldSchema's doc comment for the reasoning and its limits.
type PreflightArg struct {
	UserConfirmed         bool `json:"user_confirmed"`
	SourcesFullyExtracted bool `json:"sources_fully_extracted"`
	ChunkingReviewed      bool `json:"chunking_reviewed"`
}

// trustedWriteKey marks a request whose token may store knowledge without asking
// the user first (auth_admin.mcp_tokens.trusted_write). Set by the transport
// (internal/httpapi), which knows the token; this package stays free of it.
type trustedWriteKey struct{}

// WithTrustedWrite returns ctx marked as coming from a token that may write without
// asking the user.
func WithTrustedWrite(ctx context.Context) context.Context {
	return context.WithValue(ctx, trustedWriteKey{}, true)
}

// trustedWrite reports whether ctx was marked by WithTrustedWrite.
func trustedWrite(ctx context.Context) bool {
	v, _ := ctx.Value(trustedWriteKey{}).(bool)
	return v
}

// preflightFieldSchema returns the preflight input schema shared by the write tools.
// It exists because two things this project cares about
// cannot be checked mechanically at all: whether the user agreed to what is stored,
// and whether each chunk genuinely holds one topic (chunk.ValidateChunks only checks
// completeness and size, never meaning — see chunksFieldSchema). Requiring an
// explicit, named self-check at least makes skipping either step a deliberate lie
// instead of an accident, as with the mandatory
// entities/relations. The real, unfakeable backstop against a dishonest or careless
// agent is app_settings.approval_required (a document stays invisible to everyone but
// its creator/an admin until a human approves it) — this field raises the floor, it is
// not a substitute for that.
//
// the consent is to a short summary, not to the full text. Showing every word
// and every chunk in the chat made the agent write the document a third time and the
// user read all of it, which made saving slow for little gain — the full text is in
// the document, versioned, and can be corrected. A token marked "may save without
// asking" skips the consent entirely; the write is still audited, and with approval
// required it still waits for an admin.
func preflightFieldSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"description": "REQUIRED. Your own self-check, done BEFORE calling this tool — every field must actually be true, not just present. " +
			"If any of these is not yet true, do NOT call this tool: do the missing thing first, then call it.",
		"properties": map[string]any{
			"user_confirmed": map[string]any{
				"type": "boolean",
				"description": "You told the user, briefly, what you are about to store — title, a summary of one to three sentences, the department(s) and the number of passages — and they agreed. They do not need to see the full text or every chunk. " +
					"Not needed (may be false or left out) when this server says your token may save without asking: then save directly and tell the user afterwards what you stored.",
			},
			"sources_fully_extracted": map[string]any{
				"type":        "boolean",
				"description": "You personally read and extracted the full content of every source involved. No PDF/file was merely attached via upload_attachment while its actual content was left out of text — that would make it permanently unsearchable.",
			},
			"chunking_reviewed": map[string]any{
				"type":        "boolean",
				"description": "You looked at your split again and confirmed each passage holds exactly one topic — none mixes several unrelated ideas. The server only checks that passages are complete and within the size limit, never what they mean.",
			},
		},
		"required": []string{"sources_fully_extracted", "chunking_reviewed"},
	}
}

// preflightError returns "" when p satisfies preflightFieldSchema, else a
// caller-facing message naming exactly which check(s) are missing — nil is reported
// distinctly from "present but false" so the model can tell "you forgot the field"
// apart from "you reported not having actually done this yet". On a token that may
// write without asking user_confirmed is not required.
func preflightError(ctx context.Context, p *PreflightArg) string {
	trusted := trustedWrite(ctx)
	if p == nil {
		if trusted {
			return "preflight is required — make sure every source was actually read (not just attached) and double-check your split, THEN call this tool with preflight.sources_fully_extracted and preflight.chunking_reviewed true (this token may save without asking the user, so user_confirmed is not needed)"
		}
		return "preflight is required — tell the user briefly what you will store (title, a short summary, department, number of passages) and get their go-ahead, make sure every source was actually read (not just attached), and double-check your split, THEN call this tool with preflight reporting all three as true"
	}
	var missing []string
	if !p.UserConfirmed && !trusted {
		missing = append(missing, "user_confirmed")
	}
	if !p.SourcesFullyExtracted {
		missing = append(missing, "sources_fully_extracted")
	}
	if !p.ChunkingReviewed {
		missing = append(missing, "chunking_reviewed")
	}
	if len(missing) == 0 {
		return ""
	}
	return fmt.Sprintf(
		"preflight.%s is not true — finish that step first (see the tool's preflight description for what it means), then call this tool again",
		strings.Join(missing, ", preflight."),
	)
}

func ingestToolDefinition() map[string]any {
	entities, relations := graphFieldSchemas()
	chunks := chunksFieldSchema()
	preflight := preflightFieldSchema()
	def := map[string]any{
		"name":  ingestToolName,
		"title": "Add knowledge",
		"description": "Creates a new document (title + text). departments is REQUIRED: name at least one department (ask the user where it belongs; see list_departments). The reserved `public` (visible to every signed-in user) only when the user explicitly wants that. Until a real department exists no document can be added — propose a structure and create one first. " +
			"preflight is REQUIRED: your own self-check, every field must be true — see its own description. Do this LAST, immediately before calling this tool, once everything else below is already decided. " +
			"You split the document into search-index passages yourself, one topic per chunk, and send it ONCE: text with a line consisting solely of " + chunkMarker + " between two passages (recommended), or chunks alone — see their descriptions. Saving returns at once; the passages are embedded in the background. " +
			"entities/relations are REQUIRED: extract the people/companies/contracts/events etc. named in the text and how they relate, so explore_relationships can find them later — no server-side LLM call happens for this, it is YOUR extraction. Pass empty arrays if the text genuinely names nothing worth linking; omitting the fields is rejected with an error. " +
			"HOW TO WRITE A GOOD DOCUMENT (the full rules are in the document titled \"Agent Guide\": search_knowledge for it and read it completely with read_knowledge — until complete is true — before your first write): " +
			"(1) search_knowledge first: if the point is already stored, update or link it instead of adding a duplicate. " +
			"(2) One document = one self-contained point — one finding, decision or event, usually a paragraph to a page; not a whole project, not a single sentence. " +
			"(3) A specific title that says what the document is about, never \"Note 1\". " +
			"(4) Every source gets a clickable link INLINE in the chunk where the claim sits, not only collected at the end; prefer durable links (DOI, the official page) over copies of doubtful origin. " +
			"(5) Markdown with real headings (content_type text/markdown). " +
			"(6) Tell the user briefly what you will store (title, a summary of one to three sentences, department, number of passages) and wait for their yes — unless this server says your token may save without asking; then save and tell them afterwards.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"title": map[string]any{
					"type":        "string",
					"description": "The document's title.",
				},
				"text": textFieldSchema("The document's content, as text."),
				"content_type": map[string]any{
					"type":        "string",
					"description": "Optional logical content type, e.g. \"text/markdown\". Default: plain text.",
				},
				"departments": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "REQUIRED. Departments to file the document under, each a department id or name (see list_departments); at least one. `public` (visible to everyone) only when the user explicitly wants that. You may only use departments you belong to (admin/supervisor: any).",
				},
				"chunks":    chunks,
				"entities":  entities,
				"relations": relations,
				"preflight": preflight,
				"book": map[string]any{
					"type":        "object",
					"description": "Optional, for material taken from a BOOK: its title and edition, both required (e.g. {\"title\": \"Chemie für Laboranten\", \"edition\": \"3. Auflage 2021\"}). Mark the printed pages in the text with `<!-- page 18 -->` before each page's text; the server then reports book and page with every search hit. Material that is not a book carries its source in the title instead (e.g. \"Arbeitsblatt Säuren und Basen, Berufsschule, 2026-12-03\"). See list_books for books already used.",
					"properties": map[string]any{
						"title":   map[string]any{"type": "string"},
						"edition": map[string]any{"type": "string"},
					},
					"required": []string{"title", "edition"},
				},
				"valid_from":  validityDateSchema("Optional. The document is not in force before this instant. Default: in force at once."),
				"valid_until": validityDateSchema("Optional. The document expires after this instant: for an ordinary user it then drops out of search_knowledge (see expiring_knowledge). Default: no expiry. It can be moved later with set_knowledge_validity."),
				"approve_now": map[string]any{
					"type":        "boolean",
					"description": "Optional, admin/supervisor only. true: the document is approved at once and visible to everyone allowed to see its department (the default for them). false: it is stored as a draft and waits for approval, e.g. because a colleague should check it first. Accounts of type user1/user2 must leave this out: their document waits for approval whenever approval is required, and passing true is an error. The result names the status.",
				},
			},
			"required": []string{"preflight"},
		},
	}
	// several documents in one call. Each entry takes the fields of a single
	// document (everything above except preflight, which covers the whole call).
	// The top level therefore requires only preflight; a single document without
	// title, departments, entities or relations is refused by the handler.
	props := def["inputSchema"].(map[string]any)["properties"].(map[string]any)
	item := make(map[string]any, len(props))
	for k, v := range props {
		if k != "preflight" {
			item[k] = v
		}
	}
	props["documents"] = map[string]any{
		"type":     "array",
		"minItems": 1,
		"maxItems": maxBatchDocuments,
		"items": map[string]any{
			"type":       "object",
			"properties": item,
			"required":   []string{"title", "departments", "entities", "relations"},
		},
		"description": fmt.Sprintf("Optional: up to %d documents in one call, each with the fields of a single document (title, text or chunks, departments, entities, relations, …). Leave the top-level document fields out when you use it; preflight covers all of them. Each is stored on its own — one that fails does not stop the others, and the answer names per document its id or what to fix. For a single document leave this out and send title, departments, entities and relations at the top level (required then).", maxBatchDocuments),
	}
	return def
}

func updateToolDefinition() map[string]any {
	entities, relations := graphFieldSchemas()
	chunks := chunksFieldSchema()
	preflight := preflightFieldSchema()
	return map[string]any{
		"name":  updateToolName,
		"title": "Update knowledge",
		"description": "Replaces an existing document's title and text (a full replace, not a merge — resubmit the corrected content, same as add_knowledge). Use this instead of delete_knowledge + add_knowledge when something was wrong or incomplete. " +
			"Only the document's creator or an admin/supervisor may do this. Does not change who can see the document — that is a separate operation. " +
			"If the document was rejected (status rejected, with the reason in list_knowledge and read_knowledge), correcting it this way is how it is resubmitted: it goes back to waiting for approval, nothing else is needed. Do not add a second copy. " +
			"preflight is REQUIRED, same rule as add_knowledge: your own self-check, every field must be true. " +
			"Re-split the corrected text yourself, one topic per chunk, same rule and forms as add_knowledge: send it ONCE, as text with " + chunkMarker + " lines between the passages (recommended) or as chunks alone. " +
			"entities/relations are REQUIRED, same rule as add_knowledge: re-extract them for the corrected text, pass empty arrays if none apply. They replace this document's OLD entities/relations — but only once your new extraction is actually stored; if something goes wrong storing it, the old ones are kept rather than lost. " +
			"Read the whole document first (read_knowledge, until complete is true): what you submit replaces everything. The rules of add_knowledge for titles, source links INLINE in the chunk where the claim sits, and the user's go-ahead to a short summary apply here too. For a small change use patch_knowledge instead: it sends only what changes; the full rules are in the document titled \"Agent Guide\".",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"document_id": map[string]any{
					"type":        "string",
					"description": "The id of the document to replace (from a prior search_knowledge or add_knowledge result).",
				},
				"title": map[string]any{
					"type":        "string",
					"description": "The document's corrected title.",
				},
				"text": textFieldSchema("The document's corrected content, as text."),
				"content_type": map[string]any{
					"type":        "string",
					"description": "Optional logical content type, e.g. \"text/markdown\". Default: plain text.",
				},
				"chunks":    chunks,
				"entities":  entities,
				"relations": relations,
				"preflight": preflight,
				"book": map[string]any{
					"type":        "object",
					"description": "Optional. Leave it out to keep the stored book; pass {\"title\": \"\", \"edition\": \"\"} to remove it. For material taken from a BOOK: its title and edition, both required (e.g. {\"title\": \"Chemie für Laboranten\", \"edition\": \"3. Auflage 2021\"}). Mark the printed pages in the text with `<!-- page 18 -->` before each page's text; the server then reports book and page with every search hit. Material that is not a book carries its source in the title instead (e.g. \"Arbeitsblatt Säuren und Basen, Berufsschule, 2026-12-03\"). See list_books for books already used.",
					"properties": map[string]any{
						"title":   map[string]any{"type": "string"},
						"edition": map[string]any{"type": "string"},
					},
					"required": []string{"title", "edition"},
				},
			},
			"required": []string{"document_id", "title", "entities", "relations", "preflight"},
		},
	}
}

func deleteToolDefinition() map[string]any {
	return map[string]any{
		"name":        deleteToolName,
		"title":       "Delete knowledge",
		"description": "Moves a document into the trash: it disappears from search, lists and reading for everyone, but nothing is removed yet. It can be brought back with restore_knowledge (see list_trash) until it is removed for good, by purge_knowledge (admin/supervisor) or automatically after the retention period (30 days by default). Only the document's creator or an admin/supervisor may do this. Ask the user to confirm before calling this, unless they already gave an explicit, specific instruction to delete it.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"document_id": map[string]any{
					"type":        "string",
					"description": "The id of the document to delete (from a prior search_knowledge or add_knowledge result).",
				},
			},
			"required": []string{"document_id"},
		},
	}
}

// ingestItem is one document of an add_knowledge call: the call itself, or one entry
// of its documents list.
type ingestItem struct {
	Title       string              `json:"title"`
	Text        string              `json:"text"`
	ContentType string              `json:"content_type"`
	Chunks      *[]string           `json:"chunks"`
	Departments []string            `json:"departments"`
	Entities    *[]GraphEntityArg   `json:"entities"`
	Relations   *[]GraphRelationArg `json:"relations"`
	ValidFrom   docvalidity.Date    `json:"valid_from"`
	ValidUntil  docvalidity.Date    `json:"valid_until"`
	ApproveNow  *bool               `json:"approve_now"`
	Book        *source.Book        `json:"book"`
}

// maxBatchDocuments caps the documents of one add_knowledge call: enough to
// file the results of a session in one go, small enough that one call stays quick
// and its answer readable.
const maxBatchDocuments = 20

// ingestOutcome is the result of storing one ingestItem.
type ingestOutcome struct {
	DocumentID        string       `json:"document_id,omitempty"`
	Chunks            int          `json:"chunks,omitempty"`
	Status            string       `json:"status,omitempty"`
	IndexStatus       string       `json:"index_status,omitempty"`
	GraphStatus       string       `json:"graph_status,omitempty"`
	GraphStatusDetail string       `json:"graph_status_detail,omitempty"`
	Similar           []similarDoc `json:"similar,omitempty"`
	Error             string       `json:"error,omitempty"`
}

func (s *Server) callIngest(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.ingest == nil {
		return toolError("adding knowledge is not available on this server"), nil
	}
	var a struct {
		ingestItem
		Documents []ingestItem  `json:"documents"`
		Preflight *PreflightArg `json:"preflight"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return argsError(err)
	}
	if a.Documents != nil {
		return s.callIngestBatch(ctx, claimsJSON, a.ingestItem, a.Documents, a.Preflight)
	}
	if msg := checkIngestItem(a.ingestItem); msg != "" {
		return toolError(msg), nil
	}
	if msg := preflightError(ctx, a.Preflight); msg != "" {
		return toolError(msg), nil
	}

	out := s.storeIngestItem(ctx, claimsJSON, a.ingestItem)
	if out.Error != "" {
		return toolError(out.Error), nil
	}
	text := fmt.Sprintf("Document stored (document_id=%s, %d passage(s), status=%s, index_status=%s).", out.DocumentID, out.Chunks, out.Status, out.IndexStatus)
	text += statusNote(out.Status) + writeIndexNote(out.IndexStatus)
	if out.GraphStatus == "failed" {
		text += fmt.Sprintf(" Graph enrichment failed: %s", out.GraphStatusDetail)
	}
	text += similarNote(out.Similar)
	return map[string]any{
		"content": []any{map[string]any{"type": "text", "text": text}},
		"structuredContent": map[string]any{
			"document_id": out.DocumentID, "chunks": out.Chunks, "status": out.Status, "index_status": out.IndexStatus,
			"graph_status": out.GraphStatus, "graph_status_detail": out.GraphStatusDetail, "similar": out.Similar,
		},
		"isError": false,
	}, nil
}

// checkIngestItem returns a caller-facing message when an item misses what every
// document needs, before anything is stored.
func checkIngestItem(it ingestItem) string {
	window := docvalidity.Window{From: it.ValidFrom.Time, Until: it.ValidUntil.Time}
	if err := window.Check(); err != nil {
		return err.Error()
	}
	if strings.TrimSpace(it.Title) == "" {
		return "title is required"
	}
	// the calling agent must split text itself, one
	// topic per chunk — a call without a split is rejected outright rather than
	// silently falling back to a mechanical algorithm, same reasoning as
	// entities/relations below. The split comes as chunks, as marker lines
	// in text, or both (see resolveChunks).
	if _, _, _, msg := resolveChunks(it.Text, it.Chunks); msg != "" {
		return msg
	}
	if it.Entities == nil || it.Relations == nil {
		// entities/relations must be explicitly
		// addressed on every call — an empty array is a valid, deliberate
		// answer ("checked, nothing to link"); omitting the field is not,
		// since that is exactly how a document silently ended up with no
		// graph data before this was enforced.
		return "entities and relations are required — pass [] for either if the text genuinely has nothing to extract, but do not omit them"
	}
	if _, err := source.Normalize(it.Book); err != nil {
		return err.Error()
	}
	return ""
}

// storeIngestItem stores one checked item.
func (s *Server) storeIngestItem(ctx context.Context, claimsJSON string, it ingestItem) ingestOutcome {
	body, chunks, form, _ := resolveChunks(it.Text, it.Chunks)
	window := docvalidity.Window{From: it.ValidFrom.Time, Until: it.ValidUntil.Time}
	book, _ := source.Normalize(it.Book) // checked in checkIngestItem
	docID, chunkCount, status, outcome, err := s.ingest.AddDocument(ctx, claimsJSON, it.Title, body, it.ContentType, chunks, it.Departments, *it.Entities, *it.Relations, window, it.ApproveNow, book)
	if err != nil {
		// The error message is caller-facing and safe to surface (e.g. chunks
		// that don't reconstruct text), so the model can correct it.
		return ingestOutcome{Error: chunkErrorHint(form, it.Text, err.Error())}
	}
	return ingestOutcome{
		DocumentID: docID, Chunks: chunkCount, Status: status, IndexStatus: outcome.IndexStatus,
		GraphStatus: outcome.Graph.Status, GraphStatusDetail: outcome.Graph.Detail,
		Similar: s.similarDocuments(ctx, claimsJSON, docID, it.Title, body),
	}
}

// callIngestBatch stores several documents of one add_knowledge call. Each is
// checked and stored on its own; one that fails does not stop the others, and the
// answer names, per document in the order sent, its id or what to fix. The preflight
// of the call covers all of them.
func (s *Server) callIngestBatch(ctx context.Context, claimsJSON string, top ingestItem, docs []ingestItem, preflight *PreflightArg) (map[string]any, *rpcError) {
	if top.Title != "" || top.Text != "" || top.Chunks != nil || top.Departments != nil || top.Entities != nil || top.Relations != nil {
		return toolError("send either one document (title, text, …) or documents, not both — with documents, every field except preflight goes inside each entry"), nil
	}
	if len(docs) == 0 {
		return toolError("documents is empty — pass at least one document, or leave documents out and send a single one"), nil
	}
	if len(docs) > maxBatchDocuments {
		return toolError(fmt.Sprintf("at most %d documents per call, got %d — split them over several calls", maxBatchDocuments, len(docs))), nil
	}
	if msg := preflightError(ctx, preflight); msg != "" {
		return toolError(msg), nil
	}

	results := make([]ingestOutcome, len(docs))
	var b strings.Builder
	stored := 0
	for i, it := range docs {
		if msg := checkIngestItem(it); msg != "" {
			results[i] = ingestOutcome{Error: msg}
		} else {
			results[i] = s.storeIngestItem(ctx, claimsJSON, it)
		}
		r := results[i]
		if r.Error != "" {
			fmt.Fprintf(&b, "\n%d. %q — NOT stored: %s", i+1, it.Title, r.Error)
			continue
		}
		stored++
		fmt.Fprintf(&b, "\n%d. %q — stored (document_id=%s, %d passage(s), status=%s, index_status=%s)", i+1, it.Title, r.DocumentID, r.Chunks, r.Status, r.IndexStatus)
		if r.GraphStatus == "failed" {
			fmt.Fprintf(&b, ", graph enrichment failed: %s", r.GraphStatusDetail)
		}
		b.WriteString(similarNote(r.Similar))
	}
	text := fmt.Sprintf("%d of %d document(s) stored.", stored, len(docs)) + b.String()
	if stored < len(docs) {
		text += "\nFix the ones not stored and send only those again — the stored ones are done."
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": text}},
		"structuredContent": map[string]any{"results": results, "stored": stored},
		"isError":           stored == 0,
	}, nil
}

func (s *Server) callUpdate(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.update == nil {
		return toolError("updating knowledge is not available on this server"), nil
	}
	var a struct {
		DocumentID  string              `json:"document_id"`
		Title       string              `json:"title"`
		Text        string              `json:"text"`
		ContentType string              `json:"content_type"`
		Chunks      *[]string           `json:"chunks"`
		Entities    *[]GraphEntityArg   `json:"entities"`
		Relations   *[]GraphRelationArg `json:"relations"`
		Preflight   *PreflightArg       `json:"preflight"`
		Book        *source.Book        `json:"book"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	var book *source.Book
	if a.Book != nil {
		b, err := source.Normalize(a.Book)
		if err != nil {
			return toolError(err.Error()), nil
		}
		book = &source.Book{}
		if b != nil {
			book = b
		}
	}
	if strings.TrimSpace(a.DocumentID) == "" || strings.TrimSpace(a.Title) == "" {
		return toolError("document_id and title are required"), nil
	}
	// Same rule and forms as add_knowledge — see callIngest.
	body, chunks, form, msg := resolveChunks(a.Text, a.Chunks)
	if msg != "" {
		return toolError(msg), nil
	}
	if a.Entities == nil || a.Relations == nil {
		// Same rule as add_knowledge — see callIngest.
		return toolError("entities and relations are required — pass [] for either if the corrected text genuinely has nothing to extract, but do not omit them"), nil
	}
	if msg := preflightError(ctx, a.Preflight); msg != "" {
		return toolError(msg), nil
	}

	chunkCount, status, outcome, err := s.update.UpdateDocument(ctx, claimsJSON, a.DocumentID, a.Title, body, a.ContentType, chunks, *a.Entities, *a.Relations, book)
	if err != nil {
		return toolError(chunkErrorHint(form, a.Text, err.Error())), nil
	}

	graphStatus := outcome.Graph
	text := fmt.Sprintf("Document updated (document_id=%s, %d passage(s), status=%s, index_status=%s).", a.DocumentID, chunkCount, status, outcome.IndexStatus)
	text += statusNote(status) + writeIndexNote(outcome.IndexStatus)
	if graphStatus.Status == "failed" {
		text += fmt.Sprintf(" Graph enrichment failed (previous graph data kept): %s", graphStatus.Detail)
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

func (s *Server) callDelete(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.delete == nil {
		return toolError("deleting knowledge is not available on this server"), nil
	}
	var a struct {
		DocumentID string `json:"document_id"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.DocumentID) == "" {
		return toolError("document_id is required"), nil
	}

	if err := s.delete.DeleteDocument(ctx, claimsJSON, a.DocumentID); err != nil {
		return toolError(err.Error()), nil
	}

	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": fmt.Sprintf("Document moved to the trash (document_id=%s). restore_knowledge brings it back.", a.DocumentID)}},
		"structuredContent": map[string]any{"document_id": a.DocumentID, "deleted": true, "trashed": true},
		"isError":           false,
	}, nil
}
