package mcp

import (
	"encoding/json"
	"testing"
)

func TestInvalidIDArgument(t *testing.T) {
	const ok = "35675b2b-81af-47d4-8361-3e041b2ecaf4"
	for args, wantErr := range map[string]bool{
		``:                             false,
		`{}`:                           false,
		`{"document_id":"` + ok + `"}`: false,
		`{"document_id":"abc"}`:        true,
		`{"attachment_id":"x"}`:        true,
		`{"target_id":"abc"}`:          true,
		`{"target_id":""}`:             false,
		`{"document_id":5}`:            false,
		`{"query":"abc","document_id":"` + ok + `"}`: false,
	} {
		if got := InvalidIDArgument(json.RawMessage(args)) != ""; got != wantErr {
			t.Errorf("%s: error=%v, want %v", args, got, wantErr)
		}
	}
}
