package mcp

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestVersionTools(t *testing.T) {
	at := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
	up := &stubUpdater{}
	up.versions.list = []VersionInfo{{VersionNumber: 2, Title: "Neu", ChangedByName: "Anna", SupersededAt: at, ChunkCount: 4}}
	up.versions.content = VersionContent{VersionInfo: VersionInfo{VersionNumber: 2, Title: "Neu", SupersededAt: at}, Text: strings.Repeat("ä", 10)}

	r := callTool(t, up, "list_knowledge_versions", `{"document_id":"d1"}`)
	if text := resultText(t, r); r["isError"] != false || !strings.Contains(text, "version 2") || !strings.Contains(text, "Anna") {
		t.Errorf("list: %v", text)
	}

	r = callTool(t, up, "read_knowledge_version", `{"document_id":"d1","version_number":2,"max_chars":4}`)
	sc := r["structuredContent"].(map[string]any)
	if sc["complete"] != false || sc["next_offset"].(float64) != 4 || sc["text"] != "ääää" {
		t.Errorf("read page: %v", sc)
	}
	if !strings.Contains(resultText(t, r), "offset=4") {
		t.Errorf("read text must say how to go on: %s", resultText(t, r))
	}

	r = callTool(t, up, "restore_knowledge_version", `{"document_id":"d1","version_number":2}`)
	if r["isError"] != false || !up.versions.restored || up.versions.number != 2 || !strings.Contains(resultText(t, r), "status=pending") {
		t.Errorf("restore: %v", resultText(t, r))
	}

	for _, args := range []string{`{"document_id":"d1"}`, `{"document_id":"d1","version_number":0}`} {
		if r := callTool(t, &stubUpdater{}, "restore_knowledge_version", args); r["isError"] != true {
			t.Errorf("%s must be refused", args)
		}
	}
	bad := &stubUpdater{}
	bad.versions.err = errors.New("no such version of this document")
	if r := callTool(t, bad, "read_knowledge_version", `{"document_id":"d1","version_number":9}`); r["isError"] != true {
		t.Error("an unknown version is an error the model sees")
	}
}
