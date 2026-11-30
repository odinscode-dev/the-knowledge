package httpapi

import (
	"errors"
	"strings"

	"github.com/odinscode-dev/the-knowledge/internal/config"
)

// loginDomain is the fixed pseudo-domain behind every account's GoTrue email.
// GoTrue's password grant needs an email-shaped identifier, but Knowledge
// has no email client and sends nothing here — it exists purely so an admin
// can pick a short, memorable login name (no "@", no real address) instead of
// a real email. It is set once from KS_LOGIN_DOMAIN (config.LoginDomain);
// changing it later would strand every existing account.
var loginDomain = config.DefaultLoginDomain

// loginToEmail builds the synthetic GoTrue/profiles email for a login name.
func loginToEmail(login string) string {
	return login + "@" + loginDomain
}

// emailToLogin recovers the login name from a synthetic email built by
// loginToEmail. Safe unconditionally: every account's email is constructed
// that way, so the suffix is always present.
func emailToLogin(email string) string {
	return strings.TrimSuffix(email, "@"+loginDomain)
}

// errInvalidLogin is returned by normalizeLogin for a login name that is
// empty, contains "@" (someone pasted an email out of habit), or contains
// whitespace.
var errInvalidLogin = errors.New("login must not be empty and must not contain '@' or whitespace")

// normalizeLogin trims and lowercases a login name and rejects one that could
// not stand alone as the local part of loginToEmail's synthetic address.
func normalizeLogin(raw string) (string, error) {
	login := strings.ToLower(strings.TrimSpace(raw))
	if login == "" || strings.ContainsAny(login, "@ \t\n\r") {
		return "", errInvalidLogin
	}
	return login, nil
}
