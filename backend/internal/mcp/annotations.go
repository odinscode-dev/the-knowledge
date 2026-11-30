package mcp

// MCP tool annotations (spec: ToolAnnotations). Clients use them to decide what
// needs a confirmation: a tool that does not say it only reads is treated as one
// that may change something, so even list_departments or search_knowledge was
// held back behind a safety prompt (Perplexity).
//
// Every tool's hint is part of its registry entry (tools.go), so a tool cannot be
// registered without one and silently ship with the unsafe default.

// toolHint says what a tool does to the store.
type toolHint struct {
	// readOnly: changes nothing a user could see afterwards.
	readOnly bool
	// destructive: replaces or removes existing data or access, as opposed to only
	// adding. Only meaningful for tools that are not readOnly.
	destructive bool
	// idempotent: calling again with the same arguments changes nothing more.
	idempotent bool
	// openWorld: reaches outside the store (call_with_secret sends requests to other
	// services); every other tool stays inside it.
	openWorld bool
}

var (
	reads    = toolHint{readOnly: true}
	adds     = toolHint{}
	sets     = toolHint{idempotent: true}
	replaces = toolHint{destructive: true, idempotent: true}
	removes  = toolHint{destructive: true, idempotent: true}
)

// annotationsFor is the MCP annotations object for a tool's hint.
func annotationsFor(h toolHint) map[string]any {
	a := map[string]any{
		"readOnlyHint": h.readOnly,
		// The store is a closed world: nothing a tool does reaches outside it — except
		// the one tool that sends requests elsewhere.
		"openWorldHint": h.openWorld,
	}
	if !h.readOnly {
		a["destructiveHint"] = h.destructive
		a["idempotentHint"] = h.idempotent
	}
	return a
}
