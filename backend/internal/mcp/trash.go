package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// The trash tools. delete_knowledge moves a document
// into the trash; these three bring it back, list it, or remove it for good.
const (
	listTrashToolName = "list_trash"
	restoreToolName   = "restore_knowledge"
	purgeToolName     = "purge_knowledge"
)

// TrashedDocument is one document in the trash, as list_trash reports it.
type TrashedDocument struct {
	ID            string
	Title         string
	DeletedAt     time.Time
	DeletedByName string
	PurgeAfter    time.Time
}

func listTrashToolDefinition() map[string]any {
	return map[string]any{
		"name":  listTrashToolName,
		"title": "List the trash",
		"description": "Lists the documents in the trash: those delete_knowledge moved there. Each is hidden from everyone (search, lists, reading) until it is restored with restore_knowledge or removed for good, by purge_knowledge or after the retention period (default 30 days; an admin sets it). " +
			"An admin/supervisor sees every trashed document, everyone else only their own.",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
	}
}

func restoreToolDefinition() map[string]any {
	return map[string]any{
		"name":        restoreToolName,
		"title":       "Restore knowledge from the trash",
		"description": "Takes a document out of the trash; it is visible again exactly as before (same departments, text, files, relations). Only the document's creator or an admin/supervisor may do this.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"document_id": map[string]any{"type": "string", "description": "The id of the document in the trash (from list_trash)."},
			},
			"required": []string{"document_id"},
		},
	}
}

func purgeToolDefinition() map[string]any {
	return map[string]any{
		"name":  purgeToolName,
		"title": "Remove knowledge from the trash for good",
		"description": "Permanently removes a document that is in the trash — its content, stored files and its entries in the relationship graph. There is no undo, and backups keep their copy. " +
			"Only an admin/supervisor may do this; the removal is written to the audit log (title and author, never content). Use it for something that must disappear at once, such as a wrongly stored secret. " +
			"Ask the user to confirm before calling this, unless they already gave an explicit, specific instruction.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"document_id": map[string]any{"type": "string", "description": "The id of the document in the trash (from list_trash)."},
			},
			"required": []string{"document_id"},
		},
	}
}

func (s *Server) callListTrash(ctx context.Context, claimsJSON string) (map[string]any, *rpcError) {
	if s.delete == nil {
		return toolError("the trash is not available on this server"), nil
	}
	docs, err := s.delete.ListTrash(ctx, claimsJSON)
	if err != nil {
		s.logger.Error("mcp list_trash failed", "err", err)
		return toolError("internal error while listing the trash"), nil
	}
	items := make([]any, 0, len(docs))
	var text strings.Builder
	if len(docs) == 0 {
		text.WriteString("The trash is empty.")
	}
	for _, d := range docs {
		items = append(items, map[string]any{
			"document_id": d.ID, "title": d.Title, "deleted_at": d.DeletedAt, "deleted_by": d.DeletedByName, "purge_after": d.PurgeAfter,
		})
		fmt.Fprintf(&text, "- %s (document_id=%s), deleted %s by %s, removed for good after %s\n",
			d.Title, d.ID, d.DeletedAt.Format("2006-01-02"), d.DeletedByName, d.PurgeAfter.Format("2006-01-02"))
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": text.String()}},
		"structuredContent": map[string]any{"documents": items},
		"isError":           false,
	}, nil
}

func (s *Server) callRestoreOrPurge(ctx context.Context, claimsJSON string, args json.RawMessage, purge bool) (map[string]any, *rpcError) {
	if s.delete == nil {
		return toolError("the trash is not available on this server"), nil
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
	var (
		err  error
		text string
		key  string
	)
	if purge {
		err, text, key = s.delete.PurgeDocument(ctx, claimsJSON, a.DocumentID), "Document removed for good (document_id=%s).", "purged"
	} else {
		err, text, key = s.delete.RestoreDocument(ctx, claimsJSON, a.DocumentID), "Document restored (document_id=%s).", "restored"
	}
	if err != nil {
		return toolError(err.Error()), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": fmt.Sprintf(text, a.DocumentID)}},
		"structuredContent": map[string]any{"document_id": a.DocumentID, key: true},
		"isError":           false,
	}, nil
}
