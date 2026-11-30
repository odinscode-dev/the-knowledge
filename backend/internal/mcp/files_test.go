package mcp

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

type stubFiles struct {
	file StoredFile
	err  error
	got  struct{ doc, att string }
}

func (f *stubFiles) ReadFile(_ context.Context, _, docID, attID string, _ bool) (StoredFile, error) {
	f.got.doc, f.got.att = docID, attID
	return f.file, f.err
}

func TestReadAttachment(t *testing.T) {
	f := &stubFiles{file: StoredFile{Filename: "a.pdf", ContentType: "application/pdf", SizeBytes: 12, Data: []byte("0123456789ab"), Text: "Hallo Welt", HasText: true}}
	srv := newTestServer(&stubSearcher{})
	srv.SetFileReader(f)
	call := func(args string) map[string]any {
		resp, _, err := srv.Handle(context.Background(), `{}`,
			[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read_attachment","arguments":`+args+`}}`))
		if err != nil {
			t.Fatal(err)
		}
		return decode(t, resp).Result.(map[string]any)
	}

	r := call(`{"document_id":"d1","attachment_id":"a1","max_chars":5}`)
	sc := r["structuredContent"].(map[string]any)
	if f.got.doc != "d1" || f.got.att != "a1" || sc["encoding"] != "text" || sc["text"] != "Hallo" || sc["complete"] != false || sc["next_offset"].(float64) != 5 {
		t.Errorf("text page: %v", sc)
	}
	if !strings.Contains(resultText(t, r), "offset=5") {
		t.Errorf("must say how to go on: %s", resultText(t, r))
	}

	r = call(`{"document_id":"d1","format":"raw","max_chars":8}`)
	sc = r["structuredContent"].(map[string]any)
	if sc["encoding"] != "base64" || sc["data"] != base64.StdEncoding.EncodeToString([]byte("01234567")) || sc["complete"] != false {
		t.Errorf("raw page: %v", sc)
	}
	r = call(`{"document_id":"d1","format":"raw","offset":8}`)
	if sc := r["structuredContent"].(map[string]any); sc["complete"] != true || sc["data"] != base64.StdEncoding.EncodeToString([]byte("89ab")) {
		t.Errorf("raw last page: %v", sc)
	}

	f.file.HasText = false
	if sc := call(`{"document_id":"d1"}`)["structuredContent"].(map[string]any); sc["encoding"] != "base64" {
		t.Errorf("a file without readable text falls back to raw: %v", sc)
	}
	f.err = errors.New("no such document, or you cannot see it")
	if call(`{"document_id":"d1"}`)["isError"] != true || call(`{}`)["isError"] != true {
		t.Error("errors must reach the model")
	}
}
