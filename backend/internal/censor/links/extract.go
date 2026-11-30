// Package links is the censor's check of the external links in TK's documents:
// every URL and DOI is pulled from the texts and checked from
// this machine, not from the server, which must never fetch addresses taken from document
// texts (SSRF). Only the URL leaves the machine, nothing of the document.
package links

import (
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Kind is what a target is.
type Kind string

// The kinds.
const (
	KindURL Kind = "url"
	KindDOI Kind = "doi"
)

// Target is one link as it stands in a text, normalized: a URL without trailing punctuation,
// a DOI without its resolver or "doi:" prefix.
type Target struct {
	Kind  Kind   `json:"kind"`
	Value string `json:"value"`
}

var (
	// Parentheses may be part of a link (a datasheet "M-7024U(D)_en.pdf", a DOI "(01)00189-4");
	// trimLink drops a closing one that has no opening partner, as in a markdown link.
	urlPattern = regexp.MustCompile("https?://[^\\s<>\"'`\\]|]+")
	// A DOI: 10., a registrant code of four to nine digits, a slash and a suffix.
	doiPattern    = regexp.MustCompile(`(?i)(?:doi:\s*|\b)(10\.\d{4,9}/[^\s"'<>\]|]+)`)
	doiURLPattern = regexp.MustCompile(`(?i)^https?://(?:dx\.)?doi\.org/(10\.\d{4,9}/.+)$`)
)

// trailing are characters that end a sentence or a markdown mark rather than a link.
const trailing = ".,;:!?*_~'\""

// Extract returns the distinct targets in text, in the order they first appear.
func Extract(text string) []Target {
	var out []Target
	seen := map[string]bool{}
	add := func(t Target) {
		key := string(t.Kind) + " " + strings.ToLower(t.Value)
		if t.Value == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, t)
	}
	// URLs first, and their spans are blanked, so a DOI inside a URL is not found twice.
	blanked := []byte(text)
	for _, loc := range urlPattern.FindAllStringIndex(text, -1) {
		raw := trimLink(text[loc[0]:loc[1]])
		for i := loc[0]; i < loc[1]; i++ {
			blanked[i] = ' '
		}
		if placeholder(raw) {
			continue
		}
		if m := doiURLPattern.FindStringSubmatch(raw); m != nil {
			add(Target{Kind: KindDOI, Value: cleanDOI(m[1])})
			continue
		}
		add(Target{Kind: KindURL, Value: raw})
	}
	for _, m := range doiPattern.FindAllStringSubmatch(string(blanked), -1) {
		add(Target{Kind: KindDOI, Value: cleanDOI(m[1])})
	}
	return out
}

// trimLink drops what ends a sentence or a markdown mark from the end of a link, and closing
// parentheses without an opening partner in the link, until nothing more goes.
func trimLink(s string) string {
	for {
		before := s
		s = strings.TrimRight(s, trailing)
		if strings.HasSuffix(s, ")") && strings.Count(s, ")") > strings.Count(s, "(") {
			s = s[:len(s)-1]
		}
		if s == before {
			return s
		}
	}
}

func cleanDOI(doi string) string {
	doi = trimLink(doi)
	if unescaped, err := url.PathUnescape(doi); err == nil {
		doi = unescaped
	}
	return doi
}

// placeholder tells an example or a template from a link: a value in braces or angle
// brackets, an ellipsis, the reserved example domains.
func placeholder(raw string) bool {
	if strings.ContainsAny(raw, "{}<>…") || strings.Contains(raw, "...") {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, reserved := range []string{"example.com", "example.org", "example.net"} {
		if host == reserved || strings.HasSuffix(host, "."+reserved) {
			return true
		}
	}
	return false
}

// internalSuffixes are names that never resolve on the public internet.
var internalSuffixes = []string{".localhost", ".local", ".lan", ".internal", ".home", ".test", ".invalid"}

// Internal tells whether a URL names a host on a private network or this machine: a name
// without a dot (git, projects, a dev machine), a reserved suffix, or a private,
// loopback or link-local address. Such a link is not checked; it is meant for the people who
// can reach it, and the censor must not probe the local network.
func Internal(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" || host == "localhost" || !strings.Contains(host, ".") && net.ParseIP(host) == nil {
		return true
	}
	if slices.ContainsFunc(internalSuffixes, func(s string) bool { return strings.HasSuffix(host, s) }) {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return !public(ip)
	}
	return false
}

// public tells an address on the internet from a private, loopback, link-local, multicast or
// unspecified one.
func public(ip net.IP) bool {
	return !(ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() ||
		// carrier-grade NAT, 100.64.0.0/10
		(ip.To4() != nil && ip.To4()[0] == 100 && ip.To4()[1]&0xc0 == 64))
}
