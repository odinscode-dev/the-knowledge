package mcp

import (
	"encoding/json"
	"regexp"
)

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// idArguments are the tool arguments that hold a row id (a UUID).
var idArguments = []string{"document_id", "attachment_id", "target_id"}

// InvalidIDArgument (called by the HTTP layer before a tool runs, so the tools
// themselves still take any id their adapter is given) returns an error text when one of the id arguments is
// present but is not a UUID, "" otherwise. Such a value can name nothing; left
// to the database it ends in a `::uuid` cast error that the model sees as an
// internal error instead of what it is, a wrong argument.
func InvalidIDArgument(args json.RawMessage) string {
	if len(args) == 0 {
		return ""
	}
	var probe map[string]json.RawMessage
	if json.Unmarshal(args, &probe) != nil {
		return ""
	}
	for _, key := range idArguments {
		raw, ok := probe[key]
		if !ok {
			continue
		}
		var v string
		if json.Unmarshal(raw, &v) != nil || v == "" {
			continue
		}
		if !uuidPattern.MatchString(v) {
			return key + " must be an id (UUID), as returned by search_knowledge or list_knowledge"
		}
	}
	return ""
}
