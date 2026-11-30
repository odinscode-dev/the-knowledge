package mcp

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
)

// The prompt library. Recurring instructions — "build a release", "book the
// time on a ticket" — are ordinary documents whose title starts with "Prompt:". Every
// approved, current one the caller can see is offered through prompts/list and
// prompts/get, so a person writes a workflow once in the web interface and every
// connected agent finds it in its client's prompt menu. Placeholders in the text,
// {{name}} (required) or {{name|default}} (optional), become the prompt's arguments.

// promptTitlePrefix marks a document as a prompt; matched ignoring case.
const promptTitlePrefix = "Prompt:"

// promptLibraryMax bounds how many prompt documents are offered.
const promptLibraryMax = 200

var placeholderRE = regexp.MustCompile(`\{\{\s*([A-Za-z][A-Za-z0-9_]*)\s*(?:\|([^}]*))?\}\}`)

// libraryPrompt is one prompt document as offered.
type libraryPrompt struct {
	name       string
	title      string
	documentID string
}

// promptArgument is one placeholder of a prompt's text.
type promptArgument struct {
	name     string
	required bool
	fallback string
}

// promptName turns "Prompt: Release bauen" into "release-bauen".
func promptName(title string) string {
	rest := strings.TrimSpace(title[len(promptTitlePrefix):])
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(rest) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.TrimRight(b.String(), "-")
}

func isPromptTitle(title string) bool {
	return len(title) > len(promptTitlePrefix) && strings.EqualFold(title[:len(promptTitlePrefix)], promptTitlePrefix)
}

// promptLibrary lists the caller's visible prompt documents, by title, with unique names.
func (s *Server) promptLibrary(ctx context.Context, claimsJSON string) []libraryPrompt {
	if s.lister == nil {
		return nil
	}
	page, err := s.lister.ListDocuments(ctx, claimsJSON, DocumentListQuery{
		Title: promptTitlePrefix, Sort: "title", Order: "asc", Limit: promptLibraryMax,
		Filter: docfilter.Filter{Status: docfilter.StatusApproved, Validity: docfilter.ValidityCurrent},
	})
	if err != nil {
		if s.logger != nil {
			s.logger.Warn("prompt library unavailable", "err", err)
		}
		return nil
	}
	used := map[string]int{agentGuidePromptName: 1}
	var out []libraryPrompt
	for _, d := range page.Documents {
		if !isPromptTitle(d.Title) {
			continue
		}
		name := promptName(d.Title)
		if name == "" {
			continue
		}
		used[name]++
		if n := used[name]; n > 1 {
			name = fmt.Sprintf("%s-%d", name, n)
		}
		out = append(out, libraryPrompt{name: name, title: strings.TrimSpace(d.Title[len(promptTitlePrefix):]), documentID: d.DocumentID})
	}
	return out
}

// promptArguments are the placeholders of text, in order of first appearance.
func promptArguments(text string) []promptArgument {
	seen := map[string]bool{}
	var out []promptArgument
	for _, m := range placeholderRE.FindAllStringSubmatchIndex(text, -1) {
		name := text[m[2]:m[3]]
		if seen[name] {
			continue
		}
		seen[name] = true
		a := promptArgument{name: name, required: m[4] < 0}
		if m[4] >= 0 {
			a.fallback = strings.TrimSpace(text[m[4]:m[5]])
		}
		out = append(out, a)
	}
	return out
}

// fillPrompt replaces the placeholders with args; missing names the required ones
// left out.
func fillPrompt(text string, args map[string]string) (filled string, missing []string) {
	for _, a := range promptArguments(text) {
		if a.required && strings.TrimSpace(args[a.name]) == "" {
			missing = append(missing, a.name)
		}
	}
	sort.Strings(missing)
	filled = placeholderRE.ReplaceAllStringFunc(text, func(m string) string {
		sub := placeholderRE.FindStringSubmatch(m)
		if v, ok := args[sub[1]]; ok && strings.TrimSpace(v) != "" {
			return v
		}
		return strings.TrimSpace(sub[2])
	})
	return filled, missing
}

// promptDescription is the first line of the text when it is a quote ("> ..."),
// else a plain pointer to the document.
func promptDescription(title, text string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, ">") {
			return strings.TrimSpace(strings.TrimLeft(line, "> "))
		}
		break
	}
	return "Workflow from the knowledge base: " + title
}

// libraryPromptEntries is the prompts/list entries of the library. Reading every
// prompt's text for its arguments and description costs one read per prompt; the
// library is small by nature (a handful to a few dozen workflows).
func (s *Server) libraryPromptEntries(ctx context.Context, claimsJSON string) []any {
	var out []any
	for _, p := range s.promptLibrary(ctx, claimsJSON) {
		doc, err := s.lister.ReadDocument(ctx, claimsJSON, p.documentID)
		if err != nil {
			continue
		}
		args := []any{}
		for _, a := range promptArguments(doc.Text) {
			desc := "Fills {{" + a.name + "}} in the workflow."
			if !a.required && a.fallback != "" {
				desc += " Default: " + a.fallback
			}
			args = append(args, map[string]any{"name": a.name, "description": desc, "required": a.required})
		}
		out = append(out, map[string]any{
			"name": p.name, "title": p.title,
			"description": promptDescription(p.title, doc.Text),
			"arguments":   args,
		})
	}
	return out
}

// getLibraryPrompt answers prompts/get for a library prompt; ok is false when name is
// not one.
func (s *Server) getLibraryPrompt(ctx context.Context, claimsJSON, name string, args map[string]string) (map[string]any, *rpcError, bool) {
	for _, p := range s.promptLibrary(ctx, claimsJSON) {
		if p.name != name {
			continue
		}
		doc, err := s.lister.ReadDocument(ctx, claimsJSON, p.documentID)
		if err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: "unknown prompt: " + name}, true
		}
		text, missing := fillPrompt(doc.Text, args)
		if len(missing) > 0 {
			return nil, &rpcError{Code: codeInvalidParams, Message: "missing required arguments: " + strings.Join(missing, ", ")}, true
		}
		return map[string]any{
			"description": promptDescription(p.title, doc.Text),
			"messages": []any{map[string]any{"role": "user", "content": map[string]any{
				"type": "text",
				"text": text + fmt.Sprintf("\n\n(Workflow %q from the knowledge base, document_id=%s.)", p.title, p.documentID),
			}}},
		}, nil, true
	}
	return nil, nil, false
}
