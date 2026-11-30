package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// tools/list and tools/call read the same registry, so every listed tool
// reaches a handler — none answers "unknown tool" — and nothing unlisted is callable.
func TestRegistry_EveryListedToolIsCallable(t *testing.T) {
	s := newTestServer(nil)
	for _, raw := range toolDefinitions() {
		name := raw.(map[string]any)["name"].(string)
		params, _ := json.Marshal(map[string]any{"name": name, "arguments": map[string]any{}})
		res, rerr := func() (res map[string]any, rerr *rpcError) {
			defer func() {
				// A handler may dereference a capability this bare test server does
				// not have; reaching it is what this test is about.
				if recover() != nil {
					res = map[string]any{"reached": true}
				}
			}()
			return s.toolsCall(context.Background(), "{}", params)
		}()
		if rerr != nil {
			continue // invalid arguments: the handler ran
		}
		if text, _ := json.Marshal(res); strings.Contains(string(text), "unknown tool") {
			t.Errorf("%s is listed but not dispatched", name)
		}
	}
	params, _ := json.Marshal(map[string]any{"name": "no_such_tool", "arguments": map[string]any{}})
	res, _ := s.toolsCall(context.Background(), "{}", params)
	if text, _ := json.Marshal(res); !strings.Contains(string(text), "unknown tool") {
		t.Errorf("an unlisted tool must be unknown: %s", text)
	}
}

func TestRegistry_NamesMatchDefinitions(t *testing.T) {
	if len(registry) != len(registryByName) {
		t.Fatalf("registry has %d entries but %d names", len(registry), len(registryByName))
	}
	for _, tool := range registry {
		if got := tool.def()["name"]; got != tool.name {
			t.Errorf("entry %q builds a definition named %v", tool.name, got)
		}
	}
}

func TestBuildRegistry_RefusesDuplicates(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("a tool registered twice must stop the server")
		}
	}()
	spec := toolSpec{toolDefinition, reads, (*Server).callSearch}
	buildRegistry([]toolSpec{spec, spec})
}
