package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
)

// Attachments of a document: upload, list, delete (reading one is files.go).

func uploadAttachmentToolDefinition() map[string]any {
	return map[string]any{
		"name":  uploadAttachmentToolName,
		"title": "Upload attachment",
		"description": fmt.Sprintf(
			"Attaches a binary file (e.g. a paywalled paper's original PDF, a diagram, a scan) to an existing document. "+
				"A document may have any number of attachments; this never touches the document's own title/text — use update_knowledge for that. "+
				"Limit: %d MiB per file, decoded.", maxAttachmentBytes>>20,
		),
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"document_id": map[string]any{
					"type":        "string",
					"description": "The id of the document to attach the file to (from a prior search_knowledge or add_knowledge result).",
				},
				"filename": map[string]any{
					"type":        "string",
					"description": "The file's original name, e.g. \"sheldon-et-al-2021.pdf\".",
				},
				"content_type": map[string]any{
					"type":        "string",
					"description": "The file's MIME type, e.g. \"application/pdf\". Defaults to application/octet-stream.",
				},
				"data_base64": map[string]any{
					"type":        "string",
					"description": "The file's raw bytes, base64-encoded.",
				},
			},
			"required": []string{"document_id", "filename", "data_base64"},
		},
	}
}

func listAttachmentsToolDefinition() map[string]any {
	return map[string]any{
		"name":        listAttachmentsToolName,
		"title":       "List attachments",
		"description": "Lists the files attached to a document: id, filename, content type, size, who uploaded it, when. Use the returned attachment id with delete_attachment.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"document_id": map[string]any{
					"type":        "string",
					"description": "The id of the document whose attachments to list.",
				},
			},
			"required": []string{"document_id"},
		},
	}
}

func deleteAttachmentToolDefinition() map[string]any {
	return map[string]any{
		"name":        deleteAttachmentToolName,
		"title":       "Delete attachment",
		"description": "Permanently deletes one attached file — not the document itself. There is no undo. Only the parent document's creator or an admin/supervisor may do this.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"attachment_id": map[string]any{
					"type":        "string",
					"description": "The id of the attachment to delete (from a prior list_attachments or upload_attachment result).",
				},
			},
			"required": []string{"attachment_id"},
		},
	}
}

func (s *Server) callUploadAttachment(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.attachments == nil {
		return toolError("attachment management is not available on this server"), nil
	}
	var a struct {
		DocumentID  string `json:"document_id"`
		Filename    string `json:"filename"`
		ContentType string `json:"content_type"`
		DataBase64  string `json:"data_base64"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.DocumentID) == "" || strings.TrimSpace(a.Filename) == "" || strings.TrimSpace(a.DataBase64) == "" {
		return toolError("document_id, filename and data_base64 are required"), nil
	}

	data, err := base64.StdEncoding.DecodeString(a.DataBase64)
	if err != nil {
		return toolError("data_base64 is not valid base64"), nil
	}
	if len(data) == 0 {
		return toolError("attachment has no content"), nil
	}
	if len(data) > maxAttachmentBytes {
		return toolError(fmt.Sprintf("attachment exceeds the %d MiB limit", maxAttachmentBytes>>20)), nil
	}
	contentType := a.ContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	info, err := s.attachments.UploadAttachment(ctx, claimsJSON, a.DocumentID, a.Filename, contentType, data)
	if err != nil {
		// Caller-facing error (unknown/forbidden document, too large) — safe to
		// surface, same convention as callIngest/callDelete.
		return toolError(err.Error()), nil
	}

	return map[string]any{
		"content": []any{map[string]any{"type": "text", "text": fmt.Sprintf(
			"Attachment uploaded (attachment_id=%s, document_id=%s, filename=%q, %d bytes).",
			info.ID, info.DocumentID, info.Filename, info.SizeBytes)}},
		"structuredContent": map[string]any{"attachment": info},
		"isError":           false,
	}, nil
}

func (s *Server) callListAttachments(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.attachments == nil {
		return toolError("attachment management is not available on this server"), nil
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

	list, err := s.attachments.ListAttachments(ctx, claimsJSON, a.DocumentID)
	if err != nil {
		return toolError(err.Error()), nil
	}

	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": formatAttachments(list)}},
		"structuredContent": map[string]any{"attachments": list},
		"isError":           false,
	}, nil
}

func (s *Server) callDeleteAttachment(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.attachments == nil {
		return toolError("attachment management is not available on this server"), nil
	}
	var a struct {
		AttachmentID string `json:"attachment_id"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.AttachmentID) == "" {
		return toolError("attachment_id is required"), nil
	}

	if err := s.attachments.DeleteAttachment(ctx, claimsJSON, a.AttachmentID); err != nil {
		return toolError(err.Error()), nil
	}

	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": fmt.Sprintf("Attachment deleted (attachment_id=%s).", a.AttachmentID)}},
		"structuredContent": map[string]any{"attachment_id": a.AttachmentID, "deleted": true},
		"isError":           false,
	}, nil
}

// formatAttachments renders list_attachments's result as readable text.
func formatAttachments(list []AttachmentInfo) string {
	if len(list) == 0 {
		return "No attachments."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d attachment(s):\n", len(list))
	for i, a := range list {
		fmt.Fprintf(&b, "\n%d. %s (%s, %d bytes, id=%s)\n", i+1, a.Filename, a.ContentType, a.SizeBytes, a.ID)
		if a.CreatedByName != "" || a.CreatedAt != "" {
			fmt.Fprintf(&b, "   uploaded by %s at %s\n", a.CreatedByName, a.CreatedAt)
		}
	}
	return b.String()
}
