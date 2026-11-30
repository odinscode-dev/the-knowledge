package mcp

import (
	"strings"
	"testing"
)

// A tool without an entry would ship with the client's default: "may change
// things", so a confirmation prompt even for a plain search.
func TestToolAnnotations_EveryToolHasOne(t *testing.T) {
	seen := map[string]bool{}
	for _, raw := range toolDefinitions() {
		def, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("tool definition is %T, want a map", raw)
		}
		name, _ := def["name"].(string)
		seen[name] = true
		a, ok := def["annotations"].(map[string]any)
		if !ok {
			t.Errorf("%s: no annotations — give it a hint in the registry", name)
			continue
		}
		if _, ok := a["readOnlyHint"].(bool); !ok {
			t.Errorf("%s: readOnlyHint missing", name)
		}
		if want := name == "call_with_secret" || name == "ssh_with_secret"; a["openWorldHint"] != want {
			t.Errorf("%s: openWorldHint = %v, want %v (only the secret tools leave the store)", name, a["openWorldHint"], want)
		}
	}
	if len(seen) != len(registry) {
		t.Errorf("tools/list offers %d tools, the registry has %d", len(seen), len(registry))
	}
}

func TestToolAnnotations_ReadsAreReadOnlyAndRemovalsAreDestructive(t *testing.T) {
	for _, raw := range toolDefinitions() {
		def := raw.(map[string]any)
		name := def["name"].(string)
		a := def["annotations"].(map[string]any)
		readOnly := a["readOnlyHint"] == true

		if prefix := strings.SplitN(name, "_", 2)[0]; (prefix == "delete" || prefix == "purge") && (readOnly || a["destructiveHint"] != true) {
			t.Errorf("%s removes things and must be destructive, not read-only: %v", name, a)
		}
		if readOnly {
			if _, set := a["destructiveHint"]; set {
				t.Errorf("%s: a read-only tool carries destructiveHint (%v)", name, a)
			}
		}
		for _, writes := range []string{"add_", "create_", "update_", "upload_", "approve_", "reject_", "restore_", "set_", "assign_", "attach_", "detach_", "unassign_", "rename_", "remove_"} {
			if strings.HasPrefix(name, writes) && readOnly {
				t.Errorf("%s changes things and must not be read-only", name)
			}
		}
		for _, reads := range []string{"search_", "read_", "list_", "explore_", "expiring_", "invalid_", "system_", "security_", "backup_"} {
			if strings.HasPrefix(name, reads) && !readOnly {
				t.Errorf("%s only reads and must be read-only", name)
			}
		}
	}
}
