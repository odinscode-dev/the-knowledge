package mcp

import (
	"strings"
	"testing"
)

func TestFormatAuditEvents_ShowsOrigin(t *testing.T) {
	out := formatAuditEvents([]AuditEvent{
		{OccurredAt: "t1", ActorName: "Alex", TargetType: "document", Action: "create", Channel: "web"},
		{OccurredAt: "t2", ActorName: "Alex", TargetType: "document", Action: "delete", Channel: "api", TokenLabel: "Claude Desktop"},
		{OccurredAt: "t3", ActorName: "Alex", TargetType: "document", Action: "update", Channel: "api"},
		{OccurredAt: "t4", ActorName: "Alex", TargetType: "document", Action: "create"},
	})
	for _, want := range []string{"Alex (web)", "Alex (API: Claude Desktop)", "Alex (API: no label)"} {
		if !strings.Contains(out, want) {
			t.Errorf("output must contain %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "t4 — Alex (") {
		t.Errorf("a row without a recorded origin must not claim one:\n%s", out)
	}
}
