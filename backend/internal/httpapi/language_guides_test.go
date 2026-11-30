package httpapi

import (
	"slices"
	"testing"

	"github.com/odinscode-dev/the-knowledge/onboarding"
)

// The User Guide exists in every interface language and in no other: the two
// lists are kept in one place per layer, and this holds them together.
func TestSupportedLanguagesMatchTheUserGuides(t *testing.T) {
	a := slices.Clone(supportedLanguages)
	b := slices.Clone(onboarding.Languages)
	slices.Sort(a)
	slices.Sort(b)
	if !slices.Equal(a, b) {
		t.Errorf("interface languages %v, user guide languages %v", supportedLanguages, onboarding.Languages)
	}
}
