package httpapi

import (
	"bytes"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A caller-supplied GraphRAG extraction (entities/relations) must reach
// ingest.Meta from BOTH ingest paths, not just the JSON one — a file upload
// (PDF/DOCX/...) never goes through the MCP add_knowledge tool, since that
// only accepts text, so without this a file's content could never enter the
// graph without a server-side ANTHROPIC_API_KEY.
func TestReadJSON_ParsesEntitiesAndRelations(t *testing.T) {
	body := `{
		"title": "Laboranalyse 12",
		"text": "Probe X zeigt erhöhte Werte.",
		"entities": [{"id": "e1", "name": "Probe X", "type": "sample"}],
		"relations": [{"from": "e1", "to": "e1", "type": "self"}]
	}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/documents", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	meta, _, text, err := readJSON(req)
	if err != nil {
		t.Fatalf("readJSON: %v", err)
	}
	if string(text) != "Probe X zeigt erhöhte Werte." {
		t.Fatalf("unexpected text: %q", text)
	}
	if len(meta.GraphEntities) != 1 || meta.GraphEntities[0].Name != "Probe X" {
		t.Fatalf("entities not parsed: %+v", meta.GraphEntities)
	}
	if len(meta.GraphRelations) != 1 || meta.GraphRelations[0].Type != "self" {
		t.Fatalf("relations not parsed: %+v", meta.GraphRelations)
	}
}

func TestReadMultipart_ParsesEntitiesAndRelations(t *testing.T) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	must(t, w.WriteField("title", "Laboranalyse 12"))
	must(t, w.WriteField("entities", `[{"id":"e1","name":"Probe X","type":"sample"}]`))
	must(t, w.WriteField("relations", `[{"from":"e1","to":"e1","type":"self"}]`))
	fw, err := w.CreateFormFile("file", "analyse.pdf")
	must(t, err)
	_, err = fw.Write([]byte("%PDF-1.4 fake"))
	must(t, err)
	must(t, w.Close())

	req := httptest.NewRequest(http.MethodPost, "/api/v1/documents", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())

	meta, _, filename, _, err := readMultipart(req)
	if err != nil {
		t.Fatalf("readMultipart: %v", err)
	}
	if filename != "analyse.pdf" {
		t.Fatalf("unexpected filename: %q", filename)
	}
	if len(meta.GraphEntities) != 1 || meta.GraphEntities[0].Name != "Probe X" {
		t.Fatalf("entities not parsed: %+v", meta.GraphEntities)
	}
	if len(meta.GraphRelations) != 1 || meta.GraphRelations[0].Type != "self" {
		t.Fatalf("relations not parsed: %+v", meta.GraphRelations)
	}
}

func TestReadMultipart_RejectsInvalidEntitiesJSON(t *testing.T) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	must(t, w.WriteField("title", "x"))
	must(t, w.WriteField("entities", `not json`))
	fw, err := w.CreateFormFile("file", "x.pdf")
	must(t, err)
	_, err = fw.Write([]byte("data"))
	must(t, err)
	must(t, w.Close())

	req := httptest.NewRequest(http.MethodPost, "/api/v1/documents", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())

	if _, _, _, _, err := readMultipart(req); err == nil {
		t.Fatal("expected an error for invalid entities JSON, got nil")
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// A file over the upload limit must be refused, not stored cut off at the limit
// as if it were whole.
func TestReadMultipart_RefusesOversizedFile(t *testing.T) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, err := w.CreateFormFile("file", "big.bin")
	must(t, err)
	_, err = fw.Write(make([]byte, maxFileBytes+1))
	must(t, err)
	must(t, w.Close())

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/documents", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Body = http.MaxBytesReader(rec, req.Body, maxFileBytes+multipartSlack)

	_, _, _, data, err := readMultipart(req)
	if err == nil {
		t.Fatalf("an oversized file was accepted (%d bytes kept)", len(data))
	}
	var coded codedError
	if !errors.As(err, &coded) || coded.apiErr != errUploadTooLarge {
		t.Fatalf("error = %v, want upload_too_large", err)
	}
}

// A body far beyond the limit is cut off by the body limit, not spooled to disk.
func TestReadMultipart_RefusesOversizedBody(t *testing.T) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, err := w.CreateFormFile("file", "big.bin")
	must(t, err)
	_, err = fw.Write(make([]byte, maxFileBytes+multipartSlack+1))
	must(t, err)
	must(t, w.Close())

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/documents", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Body = http.MaxBytesReader(rec, req.Body, maxFileBytes+multipartSlack)

	_, _, _, _, err = readMultipart(req)
	var coded codedError
	if !errors.As(err, &coded) || coded.apiErr != errUploadTooLarge {
		t.Fatalf("error = %v, want upload_too_large", err)
	}
}
