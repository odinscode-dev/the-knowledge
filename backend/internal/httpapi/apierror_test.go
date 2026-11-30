package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/backup"
)

func TestRegistry_everyCodeHasTextAndKnownPlaceholders(t *testing.T) {
	if len(registry) == 0 {
		t.Fatal("no errors defined")
	}
	for _, code := range definedCodes() {
		e := registry[code]
		if strings.TrimSpace(e.text) == "" {
			t.Errorf("%s has no text", code)
		}
		if !codePattern.MatchString(code) {
			t.Errorf("%s is not a well-formed code", code)
		}
	}
}

func TestDefineError_rejectsDuplicatesAndMalformedCodes(t *testing.T) {
	for name, fn := range map[string]func(){
		"duplicate": func() { defineError("internal_error", "again") },
		"malformed": func() { defineError("Not A Code", "x") },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: expected a panic", name)
				}
			}()
			fn()
		}()
	}
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) errorBody {
	t.Helper()
	var b errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		t.Fatalf("body is not JSON: %v: %s", err, rec.Body.String())
	}
	return b
}

func TestWriteError_sendsTextCodeAndParams(t *testing.T) {
	rec := httptest.NewRecorder()
	writeError(rec, http.StatusBadRequest, errCompanyNameTooLong, errParams{"max": 120})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", rec.Code)
	}
	b := decodeBody(t, rec)
	if b.Code != "company_name_too_long" || b.Error != "company name must be 120 characters or fewer" {
		t.Errorf("body = %+v", b)
	}
	if b.Params["max"] != float64(120) {
		t.Errorf("params = %v", b.Params)
	}
}

func TestWriteError_withoutParamsOmitsThem(t *testing.T) {
	rec := httptest.NewRecorder()
	writeError(rec, http.StatusForbidden, errAdminOnly)
	if strings.Contains(rec.Body.String(), "params") {
		t.Errorf("params should be omitted: %s", rec.Body.String())
	}
	if b := decodeBody(t, rec); b.Error != "admin only" || b.Code != "admin_only" {
		t.Errorf("body = %+v", b)
	}
}

func TestWriteFailure_codedErrorKeepsItsCode_otherwiseInternal(t *testing.T) {
	rec := httptest.NewRecorder()
	writeFailure(rec, http.StatusBadRequest, newError(errNameTooLong, errParams{"max": 60}))
	if rec.Code != http.StatusBadRequest || decodeBody(t, rec).Code != "name_too_long" {
		t.Errorf("coded: %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	writeFailure(rec, http.StatusBadRequest, errors.New("pq: connection refused on 10.0.0.5"))
	if rec.Code != http.StatusInternalServerError || decodeBody(t, rec).Code != "internal_error" {
		t.Errorf("uncoded: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "10.0.0.5") {
		t.Error("the text of an unexpected failure must not reach the client")
	}
}

func TestCodedError_isMatchedByCode(t *testing.T) {
	err := newError(errGroupUnknown)
	if !errors.Is(err, newError(errGroupUnknown)) {
		t.Error("the same code should match")
	}
	if errors.Is(err, newError(errUserNotFound)) {
		t.Error("another code must not match")
	}
	wrapped := errors.Join(errors.New("context"), err)
	if !errors.Is(wrapped, newError(errGroupUnknown)) {
		t.Error("a wrapped coded error should still match")
	}
}

func TestRender_fillsPlaceholdersAndLeavesUnknownOnes(t *testing.T) {
	if got := errNameTooLong.render(errParams{"max": 60}); got != "name must be 60 characters or fewer" {
		t.Errorf("render = %q", got)
	}
	if got := errNameTooLong.render(nil); got != "name must be {max} characters or fewer" {
		t.Errorf("render without params = %q", got)
	}
}

// The interface has a translation for exactly the codes the API defines: a code
// without one would show the server's English text, a translation without a
// code is dead weight. The frontend's English catalog is the reference.
func TestRegistry_matchesTheFrontendCatalog(t *testing.T) {
	path := filepath.Join("..", "..", "..", "frontend", "src", "app", "i18n", "catalog", "errors.en.ts")
	src, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("frontend sources not available: %v", err)
	}
	inCatalog := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^\s*"error\.([a-z0-9_]+)":`).FindAllStringSubmatch(string(src), -1) {
		inCatalog[m[1]] = true
	}
	// Not an API code: the interface's own text for an answer that carried none.
	delete(inCatalog, "http_error")

	var missing, extra []string
	for _, code := range definedCodes() {
		if !inCatalog[code] {
			missing = append(missing, code)
		}
	}
	for code := range inCatalog {
		if _, ok := registry[code]; !ok {
			extra = append(extra, code)
		}
	}
	sort.Strings(extra)
	if len(missing) > 0 {
		t.Errorf("codes without a translation in errors.en.ts: %v", missing)
	}
	if len(extra) > 0 {
		t.Errorf("entries in errors.en.ts that no code defines: %v", extra)
	}
}

// Every placeholder in a message must be one the interface can fill: the
// catalog text uses the same {names} as the API's own text.
func TestRegistry_placeholdersAppearInTheFrontendCatalog(t *testing.T) {
	path := filepath.Join("..", "..", "..", "frontend", "src", "app", "i18n", "catalog", "errors.en.ts")
	src, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("frontend sources not available: %v", err)
	}
	lines := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^\s*"error\.([a-z0-9_]+)":\s*(.*)$`).FindAllStringSubmatch(string(src), -1) {
		lines[m[1]] = m[2]
	}
	for _, code := range definedCodes() {
		for _, name := range placeholdersOf(registry[code].text) {
			if line, ok := lines[code]; ok && !strings.Contains(line, "{"+name+"}") {
				t.Errorf("%s: the API text uses {%s} but the interface text does not", code, name)
			}
		}
	}
}

func TestUnauthorized_sendsTheCodeAndTheChallenge(t *testing.T) {
	rec := httptest.NewRecorder()
	unauthorized(rec)
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != "Bearer" {
		t.Fatalf("status %d, header %q", rec.Code, rec.Header().Get("WWW-Authenticate"))
	}
	if b := decodeBody(t, rec); b.Code != "unauthenticated" || b.Error != "unauthenticated" {
		t.Errorf("body = %+v", b)
	}
}

func TestBackupValidation_isSentWithItsCodeAndValues(t *testing.T) {
	tgt := backup.Target{Kind: backup.KindS3, Settings: backup.Settings{Endpoint: "https://s3.example.com", Bucket: "AB"}}
	err := tgt.Normalize()
	var ve *backup.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("Normalize error = %v, want a ValidationError", err)
	}
	rec := httptest.NewRecorder()
	writeBackupValidation(rec, ve)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d", rec.Code)
	}
	if b := decodeBody(t, rec); b.Code != "target_bucket_invalid" {
		t.Errorf("body = %+v", b)
	}

	tgt = backup.Target{Kind: "ftp"}
	if err := tgt.Normalize(); !errors.As(err, &ve) || ve.Code != "target_kind_unknown" || ve.Params["kind"] != "ftp" {
		t.Errorf("unknown kind: %v", err)
	}
}

func TestBackupValidation_everyCodeIsRegisteredAsAPICode(t *testing.T) {
	codes, _ := backup.ValidationTexts()
	for _, c := range codes {
		if _, ok := backupErrors[c]; !ok {
			t.Errorf("backup code %s is not registered", c)
		}
		if _, ok := registry[c]; !ok {
			t.Errorf("backup code %s is not in the API registry", c)
		}
	}
}
