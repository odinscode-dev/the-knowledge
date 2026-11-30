package mcp

import (
	"strings"

	"github.com/odinscode-dev/the-knowledge/onboarding"
)

// The versions of the seeded documents this server ships, as resources. The server
// writes a newer version into the stored document itself unless someone edited it by
// hand; then the curator reports seed_outdated, and an agent compares the stored text
// with the one here before updating the document.

const shippedURIPrefix = "knowledge://shipped/"

func shippedResources() []any {
	out := []any{map[string]any{
		"uri": shippedURIPrefix + "agent-guide", "name": "shipped-agent-guide", "title": "Agent Guide as shipped",
		"description": "The Agent Guide as this server version ships it. Compare with the stored one (" + agentGuideURI +
			") when the curator reports seed_outdated.",
		"mimeType": "text/markdown",
	}}
	for _, lang := range onboarding.Languages {
		title, _ := onboarding.UserGuide(lang)
		out = append(out, map[string]any{
			"uri": shippedURIPrefix + "user-guide/" + lang, "name": "shipped-user-guide-" + lang,
			"title":       title + " as shipped (" + lang + ")",
			"description": "The welcome document as this server version ships it, language " + lang + ".",
			"mimeType":    "text/markdown",
		})
	}
	return out
}

func shippedResource(uri string) (map[string]any, bool) {
	name, ok := strings.CutPrefix(uri, shippedURIPrefix)
	if !ok {
		return nil, false
	}
	if name == "agent-guide" {
		return map[string]any{"uri": uri, "mimeType": "text/markdown", "text": onboarding.AgentGuideMD}, true
	}
	lang, ok := strings.CutPrefix(name, "user-guide/")
	if !ok || !onboarding.IsLanguage(lang) {
		return nil, false
	}
	_, md := onboarding.UserGuide(lang)
	return map[string]any{"uri": uri, "mimeType": "text/markdown", "text": md}, true
}
