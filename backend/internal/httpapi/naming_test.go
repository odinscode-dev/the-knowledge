package httpapi

import (
	"strings"
	"testing"
)

func TestValidateEntityName(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{"trims and accepts a plain name", "  Carbide UI  ", false},
		{"accepts hyphen and underscore", "carbide-ui_v2", false},
		{"rejects empty", "   ", true},
		{"rejects too long", strings.Repeat("a", maxEntityNameLength+1), true},
		{"accepts exactly max length", strings.Repeat("a", maxEntityNameLength), false},
		{"rejects HTML/JS payload", "<img src=x onerror=alert(1)>", true},
		{"rejects punctuation like a sentence", "This is a whole sentence.", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			name, nameErr := validateEntityName(c.input)
			if c.wantErr && nameErr == nil {
				t.Fatalf("expected an error for %q, got name %q", c.input, name)
			}
			if !c.wantErr && nameErr != nil {
				t.Fatalf("expected no error for %q, got %v", c.input, nameErr)
			}
		})
	}
}

func TestIsReservedDepartmentName(t *testing.T) {
	reserved := []string{"Public", "public", "PUBLIC", "Public2", "my-public-docs", "Unassigned", "unassigned-stuff"}
	for _, name := range reserved {
		if !isReservedDepartmentName(name) {
			t.Errorf("expected %q to be treated as reserved", name)
		}
	}
	allowed := []string{"Carbide UI", "Growdog", "Journal CSC"}
	for _, name := range allowed {
		if isReservedDepartmentName(name) {
			t.Errorf("expected %q not to be treated as reserved", name)
		}
	}
}
