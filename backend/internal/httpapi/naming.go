// Shared naming rules for departments and groups. Both are short labels an
// agent or admin types into a form, not free text, so the same charset and
// length bound applies wherever a name is accepted — REST handlers and MCP
// tool adapters alike, so behavior cannot drift between the two entry points.
package httpapi

import (
	"errors"
	"regexp"
	"strings"
)

const maxEntityNameLength = 60

var entityNamePattern = regexp.MustCompile(`^[A-Za-z0-9 _-]+$`)

// validateEntityName trims the input and checks it against the shared
// department/group name rules. On success it returns the trimmed name and a nil
// error; on failure the name is "" and the error is a coded one (its text is
// meant to be sent to the caller as-is, its code lets the interface translate).
func validateEntityName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", newError(errNameRequired)
	}
	if len(name) > maxEntityNameLength {
		return "", newError(errNameTooLong, errParams{"max": maxEntityNameLength})
	}
	if !entityNamePattern.MatchString(name) {
		return "", newError(errNameCharset)
	}
	return name, nil
}

// reservedDepartmentFragments are matched as a case-insensitive substring
// anywhere in a department name, not just an exact match, so "Public2" or
// "my-public-docs" are rejected too — anything that could be confused with
// the reserved Public/Unassigned departments.
var reservedDepartmentFragments = []string{"public", "unassigned"}

func isReservedDepartmentName(name string) bool {
	lower := strings.ToLower(name)
	for _, frag := range reservedDepartmentFragments {
		if strings.Contains(lower, frag) {
			return true
		}
	}
	return false
}

// errReservedDepartment signals an attempt to rename or delete a system
// department (non-empty system_slug), checked in application code as a
// clearer error message in front of the DB trigger/RLS that ultimately
// enforces it (migration 0019).
var errReservedDepartment = errors.New("reserved department")
