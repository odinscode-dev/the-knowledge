package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
)

// readDocFilter passes the list's and the search's filters on parsed, and
// answers a value outside the allowed ones with 400 and its own code.
func TestReadDocFilter(t *testing.T) {
	rec := httptest.NewRecorder()
	f, ok := readDocFilter(rec, "pending", "expiring", "with")
	want := docfilter.Filter{Status: docfilter.StatusPending, Validity: docfilter.ValidityExpiring, Attachments: docfilter.AttachmentsWith}
	if !ok || f != want || rec.Code != http.StatusOK {
		t.Fatalf("got %+v, %v, %d", f, ok, rec.Code)
	}

	for _, c := range []struct{ status, validity, attachments, code string }{
		{"draft", "", "", "status_invalid"},
		{"", "soon", "", "validity_invalid"},
		{"", "", "yes", "attachments_invalid"},
	} {
		rec := httptest.NewRecorder()
		if _, ok := readDocFilter(rec, c.status, c.validity, c.attachments); ok {
			t.Errorf("%+v: accepted", c)
		}
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"`+c.code+`"`) {
			t.Errorf("%+v: got %d %s", c, rec.Code, rec.Body.String())
		}
	}
}

// "lapsed" is a validity value like the others.
func TestReadDocFilterLapsed(t *testing.T) {
	rec := httptest.NewRecorder()
	f, ok := readDocFilter(rec, "", "lapsed", "")
	if !ok || f.Validity != docfilter.ValidityLapsed || rec.Code != http.StatusOK {
		t.Fatalf("got %+v, %v, %d", f, ok, rec.Code)
	}
}
