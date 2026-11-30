package searchstats

import (
	"regexp"
	"strings"
	"unicode"
)

// Masked replaces a secret in a stored search term.
const Masked = "[masked]"

// A search text can hold a pasted secret. The statistics keep terms for 400 days and show them
// to admins, so a secret is replaced before anything is stored: what is never written can
// never leak through a view or an export. Words like "token" or "passwort" stay; only values
// are masked.
var (
	// Credentials with a known shape: TK tokens, Uptime Kuma keys, Anthropic/OpenAI keys,
	// GitHub, GitLab and Slack tokens, AWS access keys, JWTs and PEM key headers.
	knownSecret = regexp.MustCompile(`(?i)\b(?:ks_[a-z0-9]{16,}|uk1_[a-z0-9_-]{16,}|sk-[a-z0-9_-]{16,}|gh[pousr]_[a-z0-9]{20,}|github_pat_[a-z0-9_]{20,}|glpat-[a-z0-9_-]{16,}|xox[abpr]-[a-z0-9-]{10,}|akia[0-9a-z]{16}|eyj[a-z0-9_-]{8,}\.[a-z0-9_-]{8,}\.[a-z0-9_-]{8,})|-----begin [a-z ]*private key-----`)
	// "password: x", "token=x", "api_key x": the value after a secret's name.
	namedSecret = regexp.MustCompile(`(?i)\b(password|passwort|passwd|pwd|secret|token|api[_-]?key|apikey|private[_-]?key)(\s*[:=]\s*|\s+)("[^"]+"|'[^']+'|\S+)`)
	// The password in a URL: scheme://user:password@host.
	urlPassword = regexp.MustCompile(`(?i)(\b[a-z][a-z0-9+.-]*://[^\s:/@]+:)[^\s@/]+@`)
	// A long run of token characters; whether it is a secret is decided by looksRandom.
	longRun = regexp.MustCompile(`[A-Za-z0-9_+/=.-]{32,}`)
)

// MaskSecrets replaces every secret value in query with Masked.
func MaskSecrets(query string) string {
	query = knownSecret.ReplaceAllString(query, Masked)
	query = urlPassword.ReplaceAllString(query, "${1}"+Masked+"@")
	query = namedSecret.ReplaceAllStringFunc(query, func(m string) string {
		parts := namedSecret.FindStringSubmatch(m)
		if !looksLikeValue(parts[2], parts[3]) {
			return m
		}
		return parts[1] + parts[2] + Masked
	})
	return longRun.ReplaceAllStringFunc(query, func(m string) string {
		if looksRandom(m) {
			return Masked
		}
		return m
	})
}

// looksLikeValue tells a secret's value from the next word of a question. After ":" or "="
// it is a value ("token=abc"); after a space only when it carries a digit or a symbol
// ("passwort hunter2"), since "token chat-id" and "passwort broker" are words.
func looksLikeValue(separator, v string) bool {
	if v == Masked {
		return false
	}
	if strings.ContainsAny(separator, ":=") {
		return true
	}
	for _, r := range v {
		if unicode.IsDigit(r) || (!unicode.IsLetter(r) && r != '-') {
			return true
		}
	}
	return false
}

// looksRandom reports whether a long run is a key rather than a slug, a path or a compound
// word: it has letters and digits, and at least one segment between separators that is long
// and mixes both. A UUID (segments of at most 12) and a dated slug ("rollout-2026-10-12") stay.
func looksRandom(run string) bool {
	segments := strings.FieldsFunc(run, func(r rune) bool { return r == '-' || r == '.' || r == '/' })
	for _, s := range segments {
		if len(s) < 16 {
			continue
		}
		var letters, digits int
		for _, r := range s {
			switch {
			case unicode.IsDigit(r):
				digits++
			case unicode.IsLetter(r):
				letters++
			}
		}
		if letters > 0 && digits >= 3 {
			return true
		}
	}
	return false
}
