package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
)

const readAttachmentToolName = "read_attachment"

const (
	readFileDefaultBytes = 100_000
	readFileMaxBytes     = 300_000
)

// StoredFile is a file the server keeps for a document — its original or an
// attachment — as read_attachment hands it out. Text is the text the server
// could read out of it (plain text as it is, PDF/Office/scan through the
// extractor); HasText is false when it could not, then only Data is of use.
type StoredFile struct {
	Filename    string
	ContentType string
	SizeBytes   int64
	Data        []byte
	Text        string
	HasText     bool
}

// FileReader reads a stored file under the caller's own rights.
type FileReader interface {
	// ReadFile returns the document's original file (attachmentID empty) or one
	// of its attachments. withText asks for the readable text too.
	ReadFile(ctx context.Context, claimsJSON, docID, attachmentID string, withText bool) (StoredFile, error)
}

// SetFileReader adds read_attachment to the server.
func (s *Server) SetFileReader(f FileReader) { s.files = f }

func readAttachmentToolDefinition() map[string]any {
	return map[string]any{
		"name":  readAttachmentToolName,
		"title": "Read a stored file",
		"description": fmt.Sprintf("Reads a file the server keeps for a document: the counterpart to upload_attachment. Without attachment_id it is the document's own original (what was uploaded in the web interface); with one, that attachment (ids from list_attachments). "+
			"format=text (the default) returns the text the server can read out of the file — plain text as it is, PDF, Word/Excel/PowerPoint and scans through text extraction — in pages of up to %d characters, like read_knowledge; when the file has no readable text it falls back to raw. "+
			"format=raw returns the bytes base64-encoded in pages of up to %d bytes (default %d), for files you have to interpret yourself. If `complete` is false, call again with `offset` set to `next_offset`. "+
			"This is how a file uploaded by hand becomes searchable: read it here, then put its content into the document with update_knowledge, splitting the passages yourself. Only what you may see.",
			readKnowledgeMaxChars, readFileMaxBytes, readFileDefaultBytes),
		"inputSchema": map[string]any{
			"type":     "object",
			"required": []string{"document_id"},
			"properties": map[string]any{
				"document_id":   map[string]any{"type": "string", "description": "The document's id."},
				"attachment_id": map[string]any{"type": "string", "description": "Optional. An attachment of the document; leave out for the document's own original file."},
				"format":        map[string]any{"type": "string", "enum": []string{"text", "raw"}, "description": "Optional. text (default) or raw (base64)."},
				"offset":        map[string]any{"type": "integer", "minimum": 0, "description": "Optional. Where to start: characters for text, bytes for raw. Pass the previous page's next_offset."},
				"max_chars":     map[string]any{"type": "integer", "minimum": 1, "description": "Optional. Page size: characters for text, bytes for raw."},
			},
		},
	}
}

func (s *Server) callReadAttachment(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.files == nil {
		return toolError("reading stored files is not available on this server"), nil
	}
	var a struct {
		DocumentID   string `json:"document_id"`
		AttachmentID string `json:"attachment_id"`
		Format       string `json:"format"`
		Offset       int    `json:"offset"`
		MaxChars     int    `json:"max_chars"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.DocumentID) == "" {
		return toolError("document_id is required"), nil
	}
	if a.Format != "" && a.Format != "text" && a.Format != "raw" {
		return toolError("format must be text or raw"), nil
	}
	if a.Offset < 0 {
		return toolError("offset must not be negative"), nil
	}

	f, err := s.files.ReadFile(ctx, claimsJSON, strings.TrimSpace(a.DocumentID), strings.TrimSpace(a.AttachmentID), a.Format != "raw")
	if err != nil {
		return toolError(err.Error()), nil
	}

	out := map[string]any{
		"document_id": a.DocumentID, "filename": f.Filename, "content_type": f.ContentType, "size_bytes": f.SizeBytes,
	}
	if a.AttachmentID != "" {
		out["attachment_id"] = a.AttachmentID
	}
	head := fmt.Sprintf("%s (%s, %d bytes)", f.Filename, f.ContentType, f.SizeBytes)

	if a.Format != "raw" && f.HasText {
		maxChars := a.MaxChars
		if maxChars <= 0 {
			maxChars = readKnowledgeDefaultChars
		}
		text, next, complete, total := pageOf(f.Text, a.Offset, min(maxChars, readKnowledgeMaxChars))
		out["encoding"], out["text_length"], out["offset"], out["next_offset"], out["complete"], out["text"] = "text", total, min(a.Offset, total), next, complete, text
		body := head + "\n\n" + text
		if !complete {
			body += fmt.Sprintf("\n\n— characters %d-%d of %d. NOT the whole file yet: call read_attachment again with offset=%d for the next page.\n", min(a.Offset, total), next, total, next)
		}
		return map[string]any{"content": []any{map[string]any{"type": "text", "text": body}}, "structuredContent": out, "isError": false}, nil
	}

	size := len(f.Data)
	offset := min(a.Offset, size)
	pageSize := a.MaxChars
	if pageSize <= 0 {
		pageSize = readFileDefaultBytes
	}
	end := min(offset+min(pageSize, readFileMaxBytes), size)
	complete := end >= size
	next := end
	if complete {
		next = 0
	}
	out["encoding"], out["offset"], out["next_offset"], out["complete"] = "base64", offset, next, complete
	out["data"] = base64.StdEncoding.EncodeToString(f.Data[offset:end])
	note := ""
	if a.Format != "raw" {
		note = " (no readable text in this file; raw bytes follow)"
	}
	body := fmt.Sprintf("%s%s\nbase64 of bytes %d-%d of %d:\n%s", head, note, offset, end, size, out["data"])
	if !complete {
		body += fmt.Sprintf("\n\n— NOT the whole file yet: call read_attachment again with format=raw and offset=%d.\n", next)
	}
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": body}}, "structuredContent": out, "isError": false}, nil
}
