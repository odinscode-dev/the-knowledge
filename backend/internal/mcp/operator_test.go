package mcp

import (
	"context"
	"strings"
	"testing"
)

type stubOperator struct {
	err       error
	gotWindow int
	gotThresh int
}

func (o *stubOperator) Settings(context.Context, string) (any, error) {
	return map[string]any{"approval_required": true}, o.err
}
func (o *stubOperator) SystemOverview(context.Context, string) (any, error) {
	return map[string]any{"disk": nil}, o.err
}
func (o *stubOperator) SecurityAlerts(_ context.Context, _ string, w, th int) (any, error) {
	o.gotWindow, o.gotThresh = w, th
	return map[string]any{"alerts": []any{}}, o.err
}
func (o *stubOperator) BackupStatus(context.Context, string) (any, error) {
	return map[string]any{"health": "ok"}, o.err
}

func TestOperatorTools(t *testing.T) {
	op := &stubOperator{}
	srv := newTestServer(&stubSearcher{})
	srv.SetOperator(op)
	call := func(name, args string) map[string]any {
		resp, _, err := srv.Handle(context.Background(), `{}`,
			[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+name+`","arguments":`+args+`}}`))
		if err != nil {
			t.Fatal(err)
		}
		return decode(t, resp).Result.(map[string]any)
	}
	if r := call("read_settings", `{}`); r["isError"] != false || !strings.Contains(resultText(t, r), "approval_required") {
		t.Errorf("read_settings: %v", r)
	}
	if r := call("backup_status", `{}`); !strings.Contains(resultText(t, r), `"health": "ok"`) {
		t.Errorf("backup_status: %v", r)
	}
	call("security_alerts", `{"window_hours":6,"threshold":5}`)
	if op.gotWindow != 6 || op.gotThresh != 5 {
		t.Errorf("security_alerts arguments not passed: %+v", op)
	}
	op.err = ErrOperatorForbidden
	if r := call("system_overview", `{}`); r["isError"] != true || !strings.Contains(resultText(t, r), "administrator or supervisor") {
		t.Errorf("a refusal must reach the model: %v", r)
	}

	bare := newTestServer(&stubSearcher{})
	resp, _, _ := bare.Handle(context.Background(), `{}`,
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"system_overview","arguments":{}}}`))
	if decode(t, resp).Result.(map[string]any)["isError"] != true {
		t.Error("without an operator the tool is not available")
	}
}
