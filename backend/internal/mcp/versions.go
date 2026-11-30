package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	listVersionsToolName   = "list_knowledge_versions"
	readVersionToolName    = "read_knowledge_version"
	restoreVersionToolName = "restore_knowledge_version"
)

// VersionInfo is one archived earlier version of a document: what update_knowledge
// or a restore replaced, kept so it can be read and brought back.
type VersionInfo struct {
	VersionNumber     int       `json:"version_number"`
	Title             string    `json:"title"`
	ChangedByName     string    `json:"changed_by_name,omitempty"`
	SupersededAt      time.Time `json:"superseded_at"`
	ChunkCount        int       `json:"chunk_count"`
	TextIsApproximate bool      `json:"text_is_approximate"`
}

// VersionContent is one archived version with its complete text.
type VersionContent struct {
	VersionInfo
	ContentType string `json:"content_type,omitempty"`
	Text        string `json:"text"`
}

func listVersionsToolDefinition() map[string]any {
	return map[string]any{
		"name":  listVersionsToolName,
		"title": "List knowledge versions",
		"description": "Lists the archived earlier versions of a document, newest first: version number, title, who changed it and when it was replaced. Every update_knowledge, and every restore, archives what it replaces, so this is the document's history. " +
			"The current text is read with read_knowledge; an earlier one with read_knowledge_version. Only what you may see; an unknown or invisible document is reported as unknown.",
		"inputSchema": map[string]any{
			"type":     "object",
			"required": []string{"document_id"},
			"properties": map[string]any{
				"document_id": map[string]any{"type": "string", "description": "The document's id."},
			},
		},
	}
}

func readVersionToolDefinition() map[string]any {
	return map[string]any{
		"name":  readVersionToolName,
		"title": "Read a knowledge version",
		"description": fmt.Sprintf("Reads ONE archived version of a document completely, in pages exactly like read_knowledge: up to %d characters (default %d); if `complete` is false, call again with `offset` set to `next_offset`. "+
			"Use it to compare with the current text, or to check what a version said before restore_knowledge_version. A version stored before raw texts were kept is put together from its chunks and marked text_is_approximate.",
			readKnowledgeMaxChars, readKnowledgeDefaultChars),
		"inputSchema": map[string]any{
			"type":     "object",
			"required": []string{"document_id", "version_number"},
			"properties": map[string]any{
				"document_id":    map[string]any{"type": "string", "description": "The document's id."},
				"version_number": map[string]any{"type": "integer", "minimum": 1, "description": "The version, from list_knowledge_versions."},
				"offset":         map[string]any{"type": "integer", "minimum": 0, "description": "Optional. Character position to start at; pass the previous page's next_offset."},
				"max_chars":      map[string]any{"type": "integer", "minimum": 1, "maximum": readKnowledgeMaxChars, "description": "Optional. Page size in characters."},
			},
		},
	}
}

func restoreVersionToolDefinition() map[string]any {
	return map[string]any{
		"name":  restoreVersionToolName,
		"title": "Restore a knowledge version",
		"description": "Brings an archived version back as the document's current text. The text now in force is archived first, so nothing is lost and the restore can itself be undone the same way. Only the document's creator or an admin/supervisor may. " +
			"The restored text is split into passages by the server's own algorithm (you cannot give chunks here), and the document's entities and relations stay as they are: if the restored text changes who or what is named, correct them with update_knowledge afterwards. " +
			"A restored rejected document goes back to pending, an approved one stays approved. Read the version first (read_knowledge_version) and ask the user to confirm unless they gave an explicit instruction. Written to the audit log.",
		"inputSchema": map[string]any{
			"type":     "object",
			"required": []string{"document_id", "version_number"},
			"properties": map[string]any{
				"document_id":    map[string]any{"type": "string", "description": "The document's id."},
				"version_number": map[string]any{"type": "integer", "minimum": 1, "description": "The version to bring back, from list_knowledge_versions."},
			},
		},
	}
}

func (s *Server) callListVersions(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.update == nil {
		return toolError("document versions are not available on this server"), nil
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
	versions, err := s.update.ListVersions(ctx, claimsJSON, strings.TrimSpace(a.DocumentID))
	if err != nil {
		return toolError(err.Error()), nil
	}
	var b strings.Builder
	if len(versions) == 0 {
		b.WriteString("No earlier versions: the document has not been changed since it was created.")
	} else {
		fmt.Fprintf(&b, "%d earlier version(s), newest first:\n", len(versions))
		for _, v := range versions {
			by := ""
			if v.ChangedByName != "" {
				by = " by " + v.ChangedByName
			}
			fmt.Fprintf(&b, "\nversion %d — %q, replaced %s%s, %d passage(s)", v.VersionNumber, v.Title, v.SupersededAt.Format(time.RFC3339), by, v.ChunkCount)
			if v.TextIsApproximate {
				b.WriteString(", text approximate")
			}
		}
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": b.String()}},
		"structuredContent": map[string]any{"document_id": a.DocumentID, "versions": versions},
		"isError":           false,
	}, nil
}

func (s *Server) callReadVersion(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.update == nil {
		return toolError("document versions are not available on this server"), nil
	}
	var a struct {
		DocumentID    string `json:"document_id"`
		VersionNumber int    `json:"version_number"`
		Offset        int    `json:"offset"`
		MaxChars      int    `json:"max_chars"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.DocumentID) == "" || a.VersionNumber < 1 {
		return toolError("document_id and a version_number of 1 or more are required"), nil
	}
	if a.Offset < 0 {
		return toolError("offset must not be negative"), nil
	}
	maxChars := a.MaxChars
	if maxChars <= 0 {
		maxChars = readKnowledgeDefaultChars
	}
	maxChars = min(maxChars, readKnowledgeMaxChars)

	v, err := s.update.ReadVersion(ctx, claimsJSON, strings.TrimSpace(a.DocumentID), a.VersionNumber)
	if err != nil {
		return toolError(err.Error()), nil
	}
	text, next, complete, total := pageOf(v.Text, a.Offset, maxChars)
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n(document_id=%s, version %d, replaced %s", v.Title, a.DocumentID, v.VersionNumber, v.SupersededAt.Format(time.RFC3339))
	if v.ChangedByName != "" {
		fmt.Fprintf(&b, " by %s", v.ChangedByName)
	}
	if v.TextIsApproximate {
		b.WriteString(", text approximate")
	}
	b.WriteString(")\n\n" + text)
	if !complete {
		fmt.Fprintf(&b, "\n\n— characters %d-%d of %d. NOT the whole version yet: call read_knowledge_version again with offset=%d for the next page.\n", min(a.Offset, total), next, total, next)
	}
	return map[string]any{
		"content": []any{map[string]any{"type": "text", "text": b.String()}},
		"structuredContent": map[string]any{
			"document_id": a.DocumentID, "version_number": v.VersionNumber, "title": v.Title,
			"content_type": v.ContentType, "text_is_approximate": v.TextIsApproximate,
			"text_length": total, "offset": min(a.Offset, total), "next_offset": next, "complete": complete, "text": text,
		},
		"isError": false,
	}, nil
}

func (s *Server) callRestoreVersion(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.update == nil {
		return toolError("document versions are not available on this server"), nil
	}
	var a struct {
		DocumentID    string `json:"document_id"`
		VersionNumber int    `json:"version_number"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.DocumentID) == "" || a.VersionNumber < 1 {
		return toolError("document_id and a version_number of 1 or more are required"), nil
	}
	chunks, status, err := s.update.RestoreVersion(ctx, claimsJSON, strings.TrimSpace(a.DocumentID), a.VersionNumber)
	if err != nil {
		return toolError(err.Error()), nil
	}
	text := fmt.Sprintf("Version %d restored (document_id=%s, %d passage(s) indexed, status=%s). The text that was in force is archived as a version of its own.", a.VersionNumber, a.DocumentID, chunks, status)
	text += statusNote(status)
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": text}},
		"structuredContent": map[string]any{"document_id": a.DocumentID, "restored_version": a.VersionNumber, "chunks": chunks, "status": status},
		"isError":           false,
	}, nil
}

func purgeVersionsToolDefinition() map[string]any {
	return map[string]any{
		"name":  purgeVersionsToolName,
		"title": "Purge document versions",
		"description": "Permanently removes a document's archived EARLIER versions — the old texts that update_knowledge keeps as history. The current document is not touched. " +
			"Use this when an old text must no longer be readable (a term that has to disappear, a wrongly stored secret). There is no undo, and backups keep their copy. " +
			"Only an admin/supervisor may do this; the removal is written to the audit log (version numbers, never content). " +
			"Give `version` to remove one version, `up_to_version` to remove that one and every older one, or neither to remove all archived versions. " +
			"Ask the user to confirm before calling this, unless they already gave an explicit, specific instruction.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"document_id": map[string]any{
					"type":        "string",
					"description": "The id of the document whose history to purge.",
				},
				"version": map[string]any{
					"type":        "integer",
					"minimum":     1,
					"description": "Remove only this archived version number.",
				},
				"up_to_version": map[string]any{
					"type":        "integer",
					"minimum":     1,
					"description": "Remove this archived version number and every lower one.",
				},
			},
			"required": []string{"document_id"},
		},
	}
}

func (s *Server) callPurgeVersions(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.delete == nil {
		return toolError("purging versions is not available on this server"), nil
	}
	var a struct {
		DocumentID  string `json:"document_id"`
		Version     *int   `json:"version"`
		UpToVersion *int   `json:"up_to_version"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.DocumentID) == "" {
		return toolError("document_id is required"), nil
	}
	if a.Version != nil && a.UpToVersion != nil {
		return toolError("give either version or up_to_version, not both"), nil
	}
	if (a.Version != nil && *a.Version < 1) || (a.UpToVersion != nil && *a.UpToVersion < 1) {
		return toolError("version numbers start at 1"), nil
	}
	from, to := (*int)(nil), a.UpToVersion
	if a.Version != nil {
		from, to = a.Version, a.Version
	}

	removed, err := s.delete.PurgeVersions(ctx, claimsJSON, a.DocumentID, from, to)
	if err != nil {
		return toolError(err.Error()), nil
	}
	if a.Version != nil && removed == 0 {
		return toolError("no such version of this document"), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": fmt.Sprintf("Removed %d archived version(s) (document_id=%s).", removed, a.DocumentID)}},
		"structuredContent": map[string]any{"document_id": a.DocumentID, "removed": removed},
		"isError":           false,
	}, nil
}
