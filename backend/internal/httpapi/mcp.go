package httpapi

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/latency"
	"github.com/odinscode-dev/the-knowledge/internal/mcp"
)

// maxMCPBody caps a single JSON-RPC message. Sized for upload_attachment: a
// base64-encoded 100 MiB file (ingest.MaxAttachmentBytes) inflates to ~133 MiB
// on the wire (base64's 4/3 overhead); 140 MiB leaves headroom for the rest of
// the JSON-RPC envelope. Every other tool call is a few KiB at most, so this
// generous cap only matters for that one path.
const maxMCPBody = 140 << 20 // 140 MiB

// mcpHandler serves the MCP Streamable HTTP endpoint. Auth (PAT→JWT→principal)
// is applied by the surrounding requireAuth middleware, so every JSON-RPC call
// already runs in a known user's RLS context. We answer each request with a
// single JSON response (the transport also permits SSE; not needed for a
// stateless tool server).
func mcpHandler(srv *mcp.Server, logger *slog.Logger, rl *rateLimiter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			// GET would open a server→client SSE stream; we do not offer one.
			w.Header().Set("Allow", "POST")
			writeError(w, http.StatusMethodNotAllowed, errMethodNotAllowed)
			return
		}

		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}

		limitBody(w, r, maxMCPBody)
		body, err := io.ReadAll(r.Body)
		if isBodyTooLarge(err) {
			writeError(w, http.StatusRequestEntityTooLarge, errUploadTooLarge, errParams{"max": maxMCPBody >> 20})
			return
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, errBodyUnreadable)
			return
		}

		// Rate-limit per tool: this is the only layer that sees the tool name
		// (internal/mcp is kept DB-/dependency-free), so we cheaply pre-parse just
		// method + params.name and apply the write tier to the expensive tools
		// (add_knowledge/upload/…) and the read tier to everything else.
		var probe struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			} `json:"params"`
		}
		_ = json.Unmarshal(body, &probe)
		// A session handed out before the tools changed is over: 404 makes the client
		// initialize again and fetch the new tool list (mcp/session.go).
		if sid := r.Header.Get(mcp.SessionHeader); sid != "" && probe.Method != "initialize" && !mcp.SessionCurrent(sid) {
			writeMCPSessionExpired(w, probe.ID)
			return
		}
		// Token scopes are checked first: a call the token may not make
		// should not consume rate-limit budget either.
		if need := requiredMCPScope(probe.Method, probe.Params.Name); need != "" && !principal.HasScope(need) {
			writeMCPScopeDenied(w, probe.ID, need)
			return
		}
		if probe.Method == "tools/call" {
			if msg := mcp.InvalidIDArgument(probe.Params.Arguments); msg != "" {
				writeMCPToolError(w, probe.ID, msg)
				return
			}
		}
		if allowed, retry := rl.allowMCPTool(principal.UserID, probe.Method, probe.Params.Name); !allowed {
			tooManyRequests(w, retry)
			return
		}

		ctx := r.Context()
		if principal.TrustedWrite {
			// this token's agent may store without asking the user.
			ctx = mcp.WithTrustedWrite(ctx)
		}
		if principal.UseSecrets {
			// this token's agent may send requests with its owner's secrets.
			ctx = mcp.WithSecretsAccess(ctx)
		}
		// list_tools shows only what this token's scopes allow.
		ctx = mcp.WithToolFilter(ctx, func(tool string) bool {
			return principal.HasScope(requiredMCPScope("tools/call", tool))
		})
		started := time.Now()
		resp, isNotification, err := srv.Handle(ctx, principal.ClaimsJSON, body)
		if probe.Method == "tools/call" && mcp.KnownTool(probe.Params.Name) {
			// how long each tool takes, for the dashboard and system_overview.
			latency.Default.Since("mcp."+probe.Params.Name, started)
		}
		if err != nil {
			logger.Error("mcp handling failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		if isNotification {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if probe.Method == "initialize" {
			w.Header().Set(mcp.SessionHeader, mcp.NewSessionID())
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(resp)
	}
}

// writeMCPSessionExpired answers a request of an outdated session with HTTP 404, as
// the MCP specification asks for a session the server no longer knows.
func writeMCPSessionExpired(w http.ResponseWriter, id json.RawMessage) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	writeJSON(w, http.StatusNotFound, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": -32001, "message": mcp.SessionExpiredMessage},
	})
}

// writeMCPToolError answers a tool call with a tool-level error (isError), the
// shape a model reads and corrects itself from, without the tool having run.
func writeMCPToolError(w http.ResponseWriter, id json.RawMessage, message string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result": map[string]any{
			"content": []any{map[string]any{"type": "text", "text": message}},
			"isError": true,
		},
	})
}
