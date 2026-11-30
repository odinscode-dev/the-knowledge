package httpapi

import "slices"

// supportedLanguages are the interface languages,
// English being the default. The same list lives in the frontend catalogs
// (src/i18n) and in migration 0030's checks; a new language touches all three.
var supportedLanguages = []string{"en", "de", "es"}

func validLanguage(code string) bool { return slices.Contains(supportedLanguages, code) }
