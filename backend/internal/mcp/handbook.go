package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/odinscode-dev/the-knowledge/internal/handbook"
)

// The handbook for agents: the same text people read in the web interface, so an
// agent can explain any function in the user's language and point to the chapter.

const (
	readHandbookToolName = "read_handbook"
	handbookURIPrefix    = "knowledge://handbook/"
	handbookHits         = 5
)

func handbookToolDefinitions() []any {
	return []any{map[string]any{
		"name":  readHandbookToolName,
		"title": "Read the handbook",
		"description": "Reads TK's handbook, which explains every function for people (searching, documents, departments and groups, " +
			"connecting an assistant, working memory, task lists, scan import and sources, secrets, administration, limits). " +
			"Use it to explain to the user how something works, in their language, and name the chapter so they can read on in the " +
			"web interface (the ? at the top right). Without arguments: the table of contents. With query: the best matching sections. " +
			"With section (an id from the contents): that section.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":   map[string]any{"type": "string", "description": "Words to look for, e.g. \"Gruppe Abteilung sehen\"."},
				"section": map[string]any{"type": "string", "description": "A section id from the table of contents."},
				"lang":    map[string]any{"type": "string", "description": "de or en (default en; other languages fall back to en)."},
			},
		},
	}}
}

func (s *Server) callHandbook(_ context.Context, _, _ string, args json.RawMessage) (map[string]any, *rpcError) {
	var a struct {
		Query   string `json:"query"`
		Section string `json:"section"`
		Lang    string `json:"lang"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
		}
	}
	lang := handbook.Lang(a.Lang)
	var b strings.Builder
	switch {
	case strings.TrimSpace(a.Section) != "":
		for _, sec := range handbook.Sections(lang) {
			if sec.ID == strings.TrimSpace(a.Section) {
				writeSection(&b, sec)
				return textResult(b.String(), map[string]any{"lang": lang, "sections": []handbook.Section{sec}}), nil
			}
		}
		return toolError(fmt.Sprintf("no section %q; call read_handbook without arguments for the table of contents", a.Section)), nil
	case strings.TrimSpace(a.Query) != "":
		hits := handbook.Search(lang, a.Query, handbookHits)
		if len(hits) == 0 {
			return textResult("Nothing in the handbook matches all of these words; try fewer or other words, or read the table of contents.", map[string]any{"lang": lang, "sections": []handbook.Section{}}), nil
		}
		out := make([]handbook.Section, 0, len(hits))
		for i, h := range hits {
			if i > 0 {
				b.WriteString("\n\n---\n\n")
			}
			writeSection(&b, h.Section)
			out = append(out, h.Section)
		}
		return textResult(b.String(), map[string]any{"lang": lang, "sections": out}), nil
	}
	fmt.Fprintf(&b, "Handbook (%s). Read a section with read_handbook(section=<id>, lang=%q):\n", lang, lang)
	for _, sec := range handbook.Sections(lang) {
		indent := ""
		if sec.Level == 2 {
			indent = "  "
		}
		fmt.Fprintf(&b, "%s- %s (id=%s)\n", indent, sec.Title, sec.ID)
	}
	return textResult(b.String(), map[string]any{"lang": lang, "languages": handbook.Languages()}), nil
}

func writeSection(b *strings.Builder, sec handbook.Section) {
	fmt.Fprintf(b, "%s %s (id=%s)\n\n%s", strings.Repeat("#", sec.Level), sec.Title, sec.ID, sec.Markdown)
}

// handbookResources lists the handbook in every language as an MCP resource.
func handbookResources() []any {
	var out []any
	for _, lang := range handbook.Languages() {
		out = append(out, map[string]any{
			"uri": handbookURIPrefix + lang, "name": "handbook-" + lang, "title": "Handbook (" + lang + ")",
			"description": "TK's handbook for people, every function explained (language " + lang + ").",
			"mimeType":    "text/markdown",
		})
	}
	return out
}

func handbookResource(uri string) (map[string]any, bool) {
	lang, ok := strings.CutPrefix(uri, handbookURIPrefix)
	if !ok || handbook.Lang(lang) != lang {
		return nil, false
	}
	return map[string]any{"uri": uri, "mimeType": "text/markdown", "text": handbook.Markdown(lang)}, true
}
