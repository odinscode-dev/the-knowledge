package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"

	"github.com/odinscode-dev/the-knowledge/internal/backup"
)

// Every error the HTTP API sends carries a stable machine-readable code next to
// its English text:
//
//	{"error": "cannot delete your own account", "code": "cannot_delete_self"}
//
// The text stays for agents, logs and older clients; the web interface
// translates by code (frontend/src/i18n/catalog/errors.*.ts, key "error.<code>").
// A message can carry values, written {name} in the text and sent as "params":
//
//	{"error": "company name must be 120 characters or fewer", "code": "company_name_too_long", "params": {"max": 120}}

// errParams are the values a message template fills in.
type errParams map[string]any

// apiErr is one defined error: its code and its English text (a template).
type apiErr struct {
	code string
	text string
}

// registry holds every defined error by code, so a test can check that each one
// has a translation and that no code is used twice.
var registry = map[string]*apiErr{}

var codePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// defineError registers an error at package initialisation. A malformed or
// duplicate definition is a programming error and stops the process at start.
func defineError(code, text string) *apiErr {
	if !codePattern.MatchString(code) {
		panic("httpapi: malformed error code " + code)
	}
	if _, dup := registry[code]; dup {
		panic("httpapi: duplicate error code " + code)
	}
	e := &apiErr{code: code, text: text}
	registry[code] = e
	return e
}

var placeholder = regexp.MustCompile(`\{(\w+)\}`)

// render fills the template's {placeholders} from params; one without a value
// stays as written.
func (e *apiErr) render(params errParams) string {
	if len(params) == 0 {
		return e.text
	}
	return placeholder.ReplaceAllStringFunc(e.text, func(whole string) string {
		if v, ok := params[whole[1:len(whole)-1]]; ok {
			return fmt.Sprint(v)
		}
		return whole
	})
}

// codedError is an apiErr as a Go error, for code below the handlers (naming,
// ingest, validation) that has to report a failure the interface can translate.
// Error() is the English text, so callers that only log or compare it keep
// working; the handler turns it into the response with writeFailure.
type codedError struct {
	*apiErr
	params errParams
}

func (c codedError) Error() string { return c.render(c.params) }

// newError wraps a defined error, with the values its text needs, as a Go error.
func newError(e *apiErr, params ...errParams) error {
	return codedError{apiErr: e, params: firstParams(params)}
}

func firstParams(params []errParams) errParams {
	if len(params) == 0 {
		return nil
	}
	return params[0]
}

type errorBody struct {
	Error  string    `json:"error"`
	Code   string    `json:"code"`
	Params errParams `json:"params,omitempty"`
}

// writeError sends a defined error with its status.
func writeError(w http.ResponseWriter, status int, e *apiErr, params ...errParams) {
	p := firstParams(params)
	writeJSON(w, status, errorBody{Error: e.render(p), Code: e.code, Params: p})
}

// writeFailure sends err as an API error: its code when it is (or wraps) a
// codedError, otherwise the generic internal error, never the raw text of an
// unexpected failure.
func writeFailure(w http.ResponseWriter, status int, err error) {
	var c codedError
	if errors.As(err, &c) {
		writeError(w, status, c.apiErr, c.params)
		return
	}
	writeError(w, http.StatusInternalServerError, errInternal)
}

// definedCodes lists every code, sorted (for tests and tooling).
func definedCodes() []string {
	codes := make([]string, 0, len(registry))
	for c := range registry {
		codes = append(codes, c)
	}
	sort.Strings(codes)
	return codes
}

// placeholdersOf returns the names a template uses.
func placeholdersOf(text string) []string {
	var names []string
	for _, m := range placeholder.FindAllStringSubmatch(text, -1) {
		names = append(names, m[1])
	}
	return names
}

// Is lets errors.Is match a coded error by its code, so a sentinel like
// errUnknownGroup still works although its value carries a map.
func (c codedError) Is(target error) bool {
	t, ok := target.(codedError)
	return ok && t.apiErr == c.apiErr
}

// writeErrorText sends a defined error whose English text is the one the
// failing code produced (with detail the template cannot know, such as the
// reason a file could not be read). The code is what the interface translates.
func writeErrorText(w http.ResponseWriter, status int, e *apiErr, text string) {
	writeJSON(w, status, errorBody{Error: text, Code: e.code})
}

// registerBackupCodes makes the backup package's validation codes part of the
// API's, so the registry test holds them to a translation too.
func registerBackupCodes() {
	codes, texts := backup.ValidationTexts()
	for _, c := range codes {
		backupErrors[c] = defineError(c, texts[c])
	}
}

// backupErrors maps a backup.ValidationError's code to its defined error.
var backupErrors = map[string]*apiErr{}

func init() { registerBackupCodes() }

// writeBackupValidation sends a backup.ValidationError as its coded 400.
func writeBackupValidation(w http.ResponseWriter, ve *backup.ValidationError) {
	e, ok := backupErrors[ve.Code]
	if !ok {
		writeError(w, http.StatusInternalServerError, errInternal)
		return
	}
	writeError(w, http.StatusBadRequest, e, errParams(ve.Params))
}
