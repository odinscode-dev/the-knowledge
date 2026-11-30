package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/docvalidity"
)

// validityDateSchema is the input schema of one validity date: an RFC 3339
// timestamp, or null where a tool may remove the date.
func validityDateSchema(description string) map[string]any {
	return map[string]any{
		"type":        []string{"string", "null"},
		"format":      "date-time",
		"description": description,
	}
}

// argsError turns a failure to read a tool's arguments into the right answer:
// a date that is not RFC 3339 is the model's to correct, so it is named; any
// other malformed argument is a protocol error.
func argsError(err error) (map[string]any, *rpcError) {
	var dateErr docvalidity.DateError
	if errors.As(err, &dateErr) {
		return toolError(dateErr.Error()), nil
	}
	return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
}

func setValidityToolDefinition() map[string]any {
	return map[string]any{
		"name":  setValidityToolName,
		"title": "Set knowledge validity",
		"description": "Changes whether a document is in force: mark it invalid or valid again, and move, set or remove the dates it is in force between. Only the fields you give change; the rest stay as they are. " +
			"valid=false invalidates the document by hand: it is no longer returned by search_knowledge and shows as invalid in the lists, nothing is deleted. valid=true puts it back in force. " +
			"valid_until is when it expires (null removes the expiry), valid_from when it comes into force (null removes it); valid_until must be after valid_from. Past the valid_until an ordinary user no longer finds the document in search_knowledge — admin/supervisor still do, marked expired — which is why expiring_knowledge exists: use this tool to renew a document that is about to lapse. " +
			"Only the document's creator or an admin/supervisor may do this. It is not an edit of the text: no new version is made, and it does not approve the document. Every change is written to the audit log with the values before and after and your reason. " +
			"Ask the user to confirm before invalidating a document or moving its expiry, unless they already gave an explicit, specific instruction. Give a reason: say why, in a sentence.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"document_id": map[string]any{
					"type":        "string",
					"description": "The id of the document (from a prior search_knowledge, list_knowledge or expiring_knowledge result).",
				},
				"valid": map[string]any{
					"type":        "boolean",
					"description": "false invalidates the document, true puts it back in force. Leave out to keep it as it is.",
				},
				"valid_from":  validityDateSchema("RFC 3339 timestamp with a time zone, e.g. 2026-10-01T00:00:00+02:00. null removes the date. Leave out to keep it as it is."),
				"valid_until": validityDateSchema("RFC 3339 timestamp with a time zone, e.g. 2027-03-31T23:59:59+02:00. null removes the expiry. Leave out to keep it as it is."),
				"reason": map[string]any{
					"type":        "string",
					"maxLength":   docvalidity.MaxReasonRunes,
					"description": "Why the validity changes, for the audit log. Recommended.",
				},
			},
			"required": []string{"document_id"},
		},
	}
}

func (s *Server) callSetValidity(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.update == nil {
		return toolError("changing a document's validity is not available on this server"), nil
	}
	var a struct {
		DocumentID string           `json:"document_id"`
		Valid      *bool            `json:"valid"`
		ValidFrom  docvalidity.Date `json:"valid_from"`
		ValidUntil docvalidity.Date `json:"valid_until"`
		Reason     string           `json:"reason"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return argsError(err)
	}
	if strings.TrimSpace(a.DocumentID) == "" {
		return toolError("document_id is required"), nil
	}
	change := docvalidity.Change{Valid: a.Valid, From: a.ValidFrom, Until: a.ValidUntil, Reason: strings.TrimSpace(a.Reason)}
	if err := change.Validate(); err != nil {
		return toolError(err.Error()), nil
	}

	res, err := s.update.SetValidity(ctx, claimsJSON, a.DocumentID, change)
	if err != nil {
		return toolError(err.Error()), nil
	}
	return map[string]any{
		"content": []any{map[string]any{"type": "text", "text": validityText(a.DocumentID, res)}},
		"structuredContent": map[string]any{
			"document_id": a.DocumentID, "valid": res.Valid,
			"valid_from": formatOptionalTime(res.From), "valid_until": formatOptionalTime(res.Until),
			"expired": res.Expired, "changed": res.Changed,
		},
		"isError": false,
	}, nil
}

func validityText(docID string, res docvalidity.Result) string {
	head := "Validity changed"
	if !res.Changed {
		head = "Nothing to change, the document already has this validity"
	}
	state := "valid"
	switch {
	case !res.Valid:
		state = "invalid (invalidated by hand)"
	case res.Expired:
		state = "expired"
	}
	return fmt.Sprintf("%s (document_id=%s): %s, valid_from=%s, valid_until=%s.",
		head, docID, state, orNone(res.From), orNone(res.Until))
}

func orNone(t *time.Time) string {
	if t == nil {
		return "none"
	}
	return t.Format(time.RFC3339)
}

// formatOptionalTime is a timestamp for structuredContent: RFC 3339, or null.
func formatOptionalTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.Format(time.RFC3339)
}
