package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Fixed documents as MCP resources and prompts.
//
// A connecting agent used to find the Agent Guide only by searching for its
// title and then paging through read_knowledge. Clients that speak MCP
// resources can now read it in one call under a stable URI, and clients that
// surface prompts can load it as a prompt. The document itself stays an
// ordinary, human-maintained document: it is looked up by its conventional
// title under the caller's row-level security on every read, so an edit in
// the web UI is what the next agent gets, and a caller who may not see it gets
// an error, never someone else's view of it.

// codeResourceNotFound is the error code the MCP specification (2025-06-18,
// "Resources", Error Handling) assigns to resources/read for a resource that
// does not exist.
const codeResourceNotFound = -32002

// agentGuideURI is the stable address of the Agent Guide; agentGuidePromptName
// the prompt that loads it.
const (
	agentGuideURI        = "knowledge://agent-guide"
	agentGuidePromptName = "agent-guide"
)

// fixedDocument is one conventional document the server exposes as a
// resource: found by its exact title, not by id, because ids differ per
// installation and a re-created guide gets a new one. Adding another fixed
// document is one more entry in fixedDocuments.
type fixedDocument struct {
	URI         string
	Name        string
	Title       string
	Description string
	// DocTitle is the document title the lookup matches exactly — the same
	// convention internal/seed uses when it seeds the document.
	DocTitle string
}

var fixedDocuments = []fixedDocument{{
	URI:   agentGuideURI,
	Name:  "agent-guide",
	Title: "Agent Guide",
	Description: "The operating rules for agents on this deployment: what to store and how, when to ask the user, " +
		"departments, chunking, sources. Read it completely before doing anything else.",
	DocTitle: onboardingDocTitle,
}}

// fixedDocumentByURI returns the fixed document for uri, or false.
func fixedDocumentByURI(uri string) (fixedDocument, bool) {
	for _, d := range fixedDocuments {
		if d.URI == uri {
			return d, true
		}
	}
	return fixedDocument{}, false
}

// fixedDocumentLookupPages bounds how many list pages a lookup walks: the
// title filter is a substring match, so documents like "Agent Guide (old)"
// come back too, but more than a few hundred of them would be absurd.
const fixedDocumentLookupPages = 5

// errFixedDocumentMissing / errFixedDocumentNotInForce are the two reasons a
// fixed document cannot be served; their text goes to the client as is.
var (
	errFixedDocumentMissing    = errors.New("no such document, or you cannot see it")
	errFixedDocumentNotInForce = errors.New("the document exists but is not in force (awaiting approval, rejected, invalidated or expired)")
)

// readFixedDocument finds the fixed document by its exact title under the
// caller's RLS and returns its whole text. Several documents may carry the
// title (a copy, a draft of a revision): an approved one in force wins, the
// oldest first, since that is the seeded one. A draft or a lapsed guide is
// never served as the rules — the agent would follow text nobody approved.
func (s *Server) readFixedDocument(ctx context.Context, claimsJSON string, d fixedDocument) (DocumentContent, error) {
	var candidates []DocumentSummary
	after := ""
	for range fixedDocumentLookupPages {
		page, err := s.lister.ListDocuments(ctx, claimsJSON, DocumentListQuery{
			Title: d.DocTitle, Sort: "created", Order: "asc", Limit: listKnowledgeMaxLimit, After: after,
		})
		if err != nil {
			return DocumentContent{}, err
		}
		for _, doc := range page.Documents {
			if strings.TrimSpace(doc.Title) == d.DocTitle {
				candidates = append(candidates, doc)
			}
		}
		if page.NextCursor == "" {
			break
		}
		after = page.NextCursor
	}
	if len(candidates) == 0 {
		return DocumentContent{}, errFixedDocumentMissing
	}
	for _, doc := range candidates {
		if doc.Status == "approved" && doc.Valid && !doc.Expired {
			content, err := s.lister.ReadDocument(ctx, claimsJSON, doc.DocumentID)
			if errors.Is(err, ErrDocumentNotFound) {
				// Deleted between the list and the read.
				return DocumentContent{}, errFixedDocumentMissing
			}
			return content, err
		}
	}
	return DocumentContent{}, errFixedDocumentNotInForce
}

// fixedDocumentError turns a failed lookup into the JSON-RPC error the client
// sees: "not found" with a reason it can act on, or an internal error.
func (s *Server) fixedDocumentError(d fixedDocument, err error) *rpcError {
	if errors.Is(err, errFixedDocumentMissing) || errors.Is(err, errFixedDocumentNotInForce) {
		return &rpcError{
			Code: codeResourceNotFound,
			Message: fmt.Sprintf("%s (%s): %v. Tell the user instead of guessing; an administrator can check that a "+
				"document titled %q exists, is approved and is visible to you.", d.Title, d.URI, err, d.DocTitle),
			Data: map[string]any{"uri": d.URI},
		}
	}
	s.logger.Error("mcp fixed document lookup failed", "uri", d.URI, "err", err)
	return &rpcError{Code: codeInternalError, Message: "internal error while reading " + d.URI}
}

// resourcesList answers resources/list. The list is static: whether the
// caller can see a document is decided on read, where the answer can say why
// not, rather than making entries appear and vanish per caller.
func (s *Server) resourcesList() map[string]any {
	resources := make([]any, 0, len(fixedDocuments))
	for _, d := range fixedDocuments {
		resources = append(resources, map[string]any{
			"uri": d.URI, "name": d.Name, "title": d.Title, "description": d.Description,
			"mimeType": "text/markdown",
		})
	}
	resources = append(resources, handbookResources()...)
	resources = append(resources, shippedResources()...)
	return map[string]any{"resources": resources}
}

// resourceContents reads one fixed document as resource contents.
func (s *Server) resourceContents(ctx context.Context, claimsJSON string, d fixedDocument) (map[string]any, *rpcError) {
	if s.lister == nil {
		return nil, &rpcError{Code: codeInternalError, Message: "reading documents is not available on this server"}
	}
	doc, err := s.readFixedDocument(ctx, claimsJSON, d)
	if err != nil {
		return nil, s.fixedDocumentError(d, err)
	}
	mimeType := doc.ContentType
	if mimeType == "" {
		mimeType = "text/markdown"
	}
	return map[string]any{"uri": d.URI, "mimeType": mimeType, "text": doc.Text}, nil
}

// resourcesRead answers resources/read: the whole document in one piece (no
// paging — a resource is read at once, and the guide is short).
func (s *Server) resourcesRead(ctx context.Context, claimsJSON string, params json.RawMessage) (map[string]any, *rpcError) {
	var p struct {
		URI string `json:"uri"`
	}
	if len(params) == 0 || json.Unmarshal(params, &p) != nil || strings.TrimSpace(p.URI) == "" {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params: uri is required"}
	}
	if contents, ok := handbookResource(strings.TrimSpace(p.URI)); ok {
		return map[string]any{"contents": []any{contents}}, nil
	}
	if contents, ok := shippedResource(strings.TrimSpace(p.URI)); ok {
		return map[string]any{"contents": []any{contents}}, nil
	}
	d, ok := fixedDocumentByURI(strings.TrimSpace(p.URI))
	if !ok {
		return nil, &rpcError{Code: codeResourceNotFound, Message: "resource not found: " + p.URI, Data: map[string]any{"uri": p.URI}}
	}
	contents, rerr := s.resourceContents(ctx, claimsJSON, d)
	if rerr != nil {
		return nil, rerr
	}
	return map[string]any{"contents": []any{contents}}, nil
}

// promptsList answers prompts/list: one prompt per fixed document worth
// loading into a conversation — today only the Agent Guide.
func (s *Server) promptsList(ctx context.Context, claimsJSON string) map[string]any {
	prompts := []any{map[string]any{
		"name":        agentGuidePromptName,
		"title":       "Load the Agent Guide",
		"description": "Loads this deployment's Agent Guide (" + agentGuideURI + ") into the conversation, with the instruction to follow it.",
		"arguments":   []any{},
	}}
	// the workflows people keep as "Prompt: ..." documents.
	prompts = append(prompts, s.libraryPromptEntries(ctx, claimsJSON)...)
	return map[string]any{"prompts": prompts}
}

// promptsGet answers prompts/get. The guide travels as an embedded resource,
// so a client can show where it came from; the text message in front of it
// carries the same instruction the initialize text gives.
func (s *Server) promptsGet(ctx context.Context, claimsJSON string, params json.RawMessage) (map[string]any, *rpcError) {
	var p struct {
		Name      string            `json:"name"`
		Arguments map[string]string `json:"arguments"`
	}
	if len(params) == 0 || json.Unmarshal(params, &p) != nil || strings.TrimSpace(p.Name) == "" {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params: name is required"}
	}
	if p.Name != agentGuidePromptName {
		if res, rerr, ok := s.getLibraryPrompt(ctx, claimsJSON, p.Name, p.Arguments); ok {
			return res, rerr
		}
		return nil, &rpcError{Code: codeInvalidParams, Message: "unknown prompt: " + p.Name}
	}
	d, _ := fixedDocumentByURI(agentGuideURI)
	contents, rerr := s.resourceContents(ctx, claimsJSON, d)
	if rerr != nil {
		return nil, rerr
	}
	return map[string]any{
		"description": "The Agent Guide of this deployment",
		"messages": []any{
			map[string]any{"role": "user", "content": map[string]any{
				"type": "text",
				"text": "Below is the Agent Guide of this knowledge server. Read it completely and follow it in everything " +
					"you do with this server. Ask the user before saving any of it into your own persistent " +
					"config/instructions file.",
			}},
			map[string]any{"role": "user", "content": map[string]any{"type": "resource", "resource": contents}},
		},
	}, nil
}

// marshalRPCError is marshalError with the error's data kept (resources/read
// names the uri it could not find, as the specification shows).
func (s *Server) marshalRPCError(id json.RawMessage, e *rpcError) []byte {
	return s.marshal(rpcResponse{JSONRPC: "2.0", ID: id, Error: e})
}
