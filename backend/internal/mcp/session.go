package mcp

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"sync"
)

// Sessions tell a client that the tool list changed. The server stays stateless: it
// keeps no session, but the Mcp-Session-Id it hands out at initialize starts with a
// fingerprint of the tool names. After an update that changes the tools, a request
// with an old id gets HTTP 404, and the MCP specification (Streamable HTTP, session
// management) obliges the client to initialize again — and so to fetch the new tool
// list. An update that leaves the tools as they are keeps every session valid.
// Requests without a session id are served as before.

// SessionHeader is the HTTP header that carries the session id.
const SessionHeader = "Mcp-Session-Id"

var toolsFingerprint = sync.OnceValue(func() string {
	names := make([]string, 0, len(registeredTools()))
	for _, t := range registeredTools() {
		names = append(names, t.name)
	}
	slices.Sort(names)
	sum := sha256.Sum256([]byte(strings.Join(names, "\n")))
	return hex.EncodeToString(sum[:8])
})

// NewSessionID returns a session id for an initialize answer: the tool fingerprint and
// a random part, so no two clients share one.
func NewSessionID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return toolsFingerprint() + "-" + hex.EncodeToString(b[:])
}

// SessionCurrent reports whether a session id was handed out for the tools this server
// offers now.
func SessionCurrent(id string) bool {
	fingerprint, _, ok := strings.Cut(id, "-")
	return ok && fingerprint == toolsFingerprint()
}

// SessionExpiredMessage is the error a client with an outdated session gets.
const SessionExpiredMessage = "session expired: the server was updated and its tools changed — " +
	"start a new session (initialize again) to get the current tool list"
