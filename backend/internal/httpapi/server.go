// Package httpapi wires the HTTP surface of the knowledge server: a health
// probe, the MCP endpoint for AI clients, and the REST retrieval API for
// non-MCP clients. All AI paths share the same auth + RLS + audit core: a
// request presents a PAT, the auth middleware exchanges it for an RLS-scoped
// context, and handlers query through db.WithUser so RLS decides visibility.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/backup"
	"github.com/odinscode-dev/the-knowledge/internal/buildinfo"
	"github.com/odinscode-dev/the-knowledge/internal/config"
	"github.com/odinscode-dev/the-knowledge/internal/curator"
	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/extract"
	"github.com/odinscode-dev/the-knowledge/internal/gitdocs"
	"github.com/odinscode-dev/the-knowledge/internal/gotrue"
	"github.com/odinscode-dev/the-knowledge/internal/graph"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/internal/mcp"
	"github.com/odinscode-dev/the-knowledge/internal/project"
	"github.com/odinscode-dev/the-knowledge/internal/scanimport"
	"github.com/odinscode-dev/the-knowledge/internal/search"
	"github.com/odinscode-dev/the-knowledge/internal/searchstats"
	"github.com/odinscode-dev/the-knowledge/internal/secrets"
	"github.com/odinscode-dev/the-knowledge/internal/storage"
	"github.com/odinscode-dev/the-knowledge/internal/tasks"
	"github.com/odinscode-dev/the-knowledge/internal/tickets"
	"github.com/odinscode-dev/the-knowledge/internal/webui"
)

// New builds the configured *http.Server. Routes that are not yet implemented
// answer 501 on purpose, so the shape is visible without pretending to work.
func New(cfg config.Config, logger *slog.Logger, database *db.DB, authr *auth.Authenticator, ingestSvc *ingest.Service, searchSvc *search.Service, graphClient *graph.Client, files *storage.Client, extractor *extract.Extractor, quality *searchstats.QualityRecorder) *http.Server {
	if cfg.LoginDomain != "" {
		loginDomain = cfg.LoginDomain
	}
	mux := http.NewServeMux()
	// The curator's report; the runs themselves are started by main.
	curatorSvc := curator.New(database, graphClient, curator.DefaultThresholds())

	// Public liveness probe — no auth.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	// Status for an uptime monitor: database, backups, off-site copy, embedding
	// service, with the reasons. Its own bearer token (KS_MONITOR_TOKEN), not a user account;
	// without one the endpoint answers 404. A token that is too short counts as none.
	monitorToken := cfg.MonitorToken
	if monitorToken != "" && len(monitorToken) < minMonitorTokenLength {
		logger.Error("KS_MONITOR_TOKEN is shorter than the minimum, the status endpoint is switched off", "min_length", minMonitorTokenLength)
		monitorToken = ""
	}
	mux.Handle("GET /api/v1/status", statusHandler(monitorToken, newStatusSources(cfg, database)))

	// Human web session (email/password via GoTrue) — public endpoints that
	// manage the session cookie. Agents use PATs and never touch these. gt is
	// also used by requireAuth to transparently rotate an expired session via
	// the refresh cookie (internal/httpapi/auth.go).
	gt := gotrue.New(cfg.GoTrueURL)
	uploads := newUploadBudget(uploadMemoryBudget)
	userSvc := userService{db: database, gt: gt, jwtSecret: cfg.JWTSecret, jwtIssuer: cfg.JWTIssuer}
	// Per-user/per-tool/per-login rate limiting. The
	// limiter sits INSIDE protected, after requireAuth, so it can key off the
	// principal; the /mcp path is skipped there and limited per-tool in
	// mcpHandler instead.
	rl := newRateLimiter(cfg)
	protected := func(h http.Handler) http.Handler {
		return requireAuth(database, authr, gt, cfg.CookieSecure, logger, scopeMiddleware(rl.restMiddleware(pathIDMiddleware(h))))
	}

	mux.Handle("POST /api/auth/login", loginHandler(database, gt, cfg.CookieSecure, logger, rl))
	mux.Handle("GET /api/auth/me", sessionMeHandler(database, authr, gt, cfg.CookieSecure, logger))
	mux.Handle("POST /api/auth/logout", logoutHandler(authr, gt, cfg.CookieSecure, logger))
	// Clearing a forced password change needs the same session-rotation
	// machinery as everything else, so this goes through `protected` too — see
	// mustChangePasswordExempt (auth.go) for why that does not deadlock it.
	mux.Handle("POST /api/auth/change-password", protected(changePasswordHandler(database, gt, logger, rl)))

	// Identity probe: returns the caller's own profile, read THROUGH RLS. It
	// proves the full chain end to end (PAT -> JWT claims -> authenticated role
	// -> RLS) and is a useful client self-check.
	mux.Handle("GET /api/v1/me", protected(meHandler(database, logger)))
	// Which code answers: the commit of the build, for a measurement to record. Behind
	// sign-in, so an anonymous visitor learns nothing about the release. "search" says how it
	// ranks (vector cutoff, reranking on or off), so a censor run records it too.
	mux.Handle("GET /api/v1/version", protected(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		body := map[string]any{"version": buildinfo.Version}
		if searchSvc != nil {
			body["search"] = searchSvc.Settings()
		}
		writeJSON(w, http.StatusOK, body)
	})))
	mux.Handle("PATCH /api/v1/me", protected(meUpdateHandler(database, logger)))

	// Reference data for the upload form: which groups the caller may restrict a
	// document to. Group writes are role-gated (RLS, migration 0007).
	mux.Handle("GET /api/v1/groups", protected(groupsHandler(database, logger)))
	mux.Handle("POST /api/v1/groups", protected(groupCreateHandler(database, logger)))
	mux.Handle("PATCH /api/v1/groups/{id}", protected(groupUpdateHandler(database, logger)))
	mux.Handle("DELETE /api/v1/groups/{id}", protected(groupDeleteHandler(database, logger)))

	// Admin: user provisioning + editing (GoTrue account + public.profiles).
	mux.Handle("GET /api/v1/users", protected(usersListHandler(database, logger)))
	mux.Handle("POST /api/v1/users", protected(usersCreateHandler(userSvc, logger)))
	mux.Handle("PATCH /api/v1/users/{id}", protected(userUpdateHandler(userSvc, logger)))
	mux.Handle("POST /api/v1/users/{id}/reset-password", protected(usersResetPasswordHandler(database, authr, gt, cfg.JWTSecret, cfg.JWTIssuer, logger)))
	mux.Handle("DELETE /api/v1/users/{id}", protected(usersDeleteHandler(userSvc, logger)))

	// Group membership (who belongs to which group). Writes are role-gated:
	// admin/supervisor manage anyone; user1 manages members of groups they
	// belong to (RLS, migration 0007). Membership carries no role to update.
	mux.Handle("GET /api/v1/memberships", protected(membershipsListHandler(database, logger)))
	mux.Handle("POST /api/v1/memberships", protected(membershipCreateHandler(database, logger)))
	mux.Handle("DELETE /api/v1/memberships/{id}", protected(membershipDeleteHandler(database, logger)))

	// Self-service PATs: every signed-in person manages their own (an agent
	// acts AS them) — not admin-gated, see internal/httpapi/tokens.go.
	mux.Handle("GET /api/v1/tokens", protected(tokensListHandler(database, logger)))
	mux.Handle("POST /api/v1/tokens", protected(tokenCreateHandler(database, logger)))
	mux.Handle("PATCH /api/v1/tokens/{id}", protected(tokenUpdateHandler(database, logger)))
	mux.Handle("POST /api/v1/tokens/{id}/revoke", protected(tokenRevokeHandler(database, logger)))
	mux.Handle("DELETE /api/v1/tokens/{id}", protected(tokenDeleteHandler(database, logger)))

	// Self-service search history: the caller's own last 8 searches
	// (internal/httpapi/search_history.go).
	mux.Handle("GET /api/v1/search-history", protected(searchHistoryListHandler(database, logger)))

	// Departments: the project/topic categories documents are filed under, and
	// (via the groups attached to them) the visibility axis — REST counterpart
	// to the MCP department tools
	// (internal/httpapi/departments.go). Role/visibility gated by RLS (0019).
	mux.Handle("GET /api/v1/departments", protected(departmentsListHandler(database, logger)))
	mux.Handle("POST /api/v1/departments", protected(departmentCreateHandler(database, logger)))
	mux.Handle("PATCH /api/v1/departments/{id}", protected(departmentUpdateHandler(database, logger)))
	mux.Handle("DELETE /api/v1/departments/{id}", protected(departmentDeleteHandler(database, logger)))
	mux.Handle("GET /api/v1/departments/{id}/groups", protected(departmentGroupsListHandler(database, logger)))
	mux.Handle("POST /api/v1/departments/{id}/groups", protected(departmentAttachGroupHandler(database, logger)))
	mux.Handle("DELETE /api/v1/departments/{id}/groups/{groupId}", protected(departmentDetachGroupHandler(database, logger)))
	mux.Handle("GET /api/v1/documents/{id}/departments", protected(documentDepartmentsListHandler(database, logger)))
	mux.Handle("POST /api/v1/documents/{id}/departments", protected(documentAssignDepartmentHandler(database, logger)))
	mux.Handle("DELETE /api/v1/documents/{id}/departments/{deptId}", protected(documentUnassignDepartmentHandler(database, logger)))
	mux.Handle("GET /api/v1/orphaned-documents", protected(orphanedDocumentsListHandler(database, logger)))

	// Admin: aggregated audit.security_event pattern alerts (internal/search's
	// shadow query writes the raw rows; this is what makes them actionable).
	mux.Handle("GET /api/v1/security-alerts", protected(securityAlertsHandler(database, logger)))

	// Ingest a document (JSON body or multipart file upload). Writes run under
	// the caller's RLS context; a new document is filed under the public
	// department, and its departments are managed separately afterwards.
	mux.Handle("POST /api/v1/documents", protected(uploads.wrap(ingestHandler(ingestSvc, extractor, database, logger))))

	// Replace a document's title/text (and graph edges) — creator or
	// admin/supervisor. Delete a document: into the trash — same rule.
	mux.Handle("PUT /api/v1/documents/{id}", protected(documentUpdateHandler(ingestSvc, logger)))
	// Invalidate/reinstate a document and move its dates — creator or
	// admin/supervisor.
	mux.Handle("PUT /api/v1/documents/{id}/validity", protected(documentValidityHandler(ingestSvc, logger)))
	mux.Handle("DELETE /api/v1/documents/{id}", protected(documentDeleteHandler(ingestSvc, logger)))
	mux.Handle("GET /api/v1/trash", protected(trashListHandler(ingestSvc, logger)))
	mux.Handle("POST /api/v1/trash/{id}/restore", protected(trashRestoreHandler(ingestSvc, logger)))
	mux.Handle("DELETE /api/v1/trash/{id}", protected(trashPurgeHandler(ingestSvc, logger)))

	// Attach a file to an existing document — multipart/form-data REST
	// counterpart to the MCP upload_attachment tool,
	// for callers that can hand over a file directly instead of base64-encoding
	// it into a JSON tool-call payload. Same creator/admin/supervisor rule.
	mux.Handle("POST /api/v1/documents/{id}/attachments", protected(uploads.wrap(documentAttachmentUploadHandler(ingestSvc, logger))))

	// Read path for attachments: list a document's
	// attachments, and stream one back for download/inline view — the REST
	// counterparts to the MCP list_attachments tool, without which the web UI
	// could neither show nor open an attached file.
	mux.Handle("GET /api/v1/documents/{id}/attachments", protected(documentAttachmentsListHandler(ingestSvc, logger)))
	mux.Handle("GET /api/v1/documents/{id}/attachments/{attachmentId}", protected(documentAttachmentFileHandler(database, files, logger)))
	mux.Handle("DELETE /api/v1/documents/{id}/attachments/{attachmentId}", protected(documentAttachmentDeleteHandler(ingestSvc, logger)))

	// Approve a draft document (when the approval switch is on) — admin/supervisor.
	mux.Handle("POST /api/v1/documents/{id}/approve", protected(documentApproveHandler(database, logger)))
	// Reject a draft awaiting approval, with a reason — admin/supervisor.
	mux.Handle("POST /api/v1/documents/{id}/reject", protected(documentRejectHandler(database, logger)))

	// Re-extract a document from its already-stored file (a document that
	// predates OCR support, or any other extractor improvement) — creator or
	// admin/supervisor for one document, admin/supervisor only for the sweep
	// over every currently-unindexed image document.
	mux.Handle("POST /api/v1/documents/{id}/reindex", protected(documentReindexHandler(ingestSvc, database, files, extractor, logger)))
	mux.Handle("POST /api/v1/documents/reindex-unindexed", protected(documentsReindexUnindexedHandler(ingestSvc, database, files, extractor, logger)))
	mux.Handle("POST /api/v1/documents/reindex-all", protected(documentsReindexAllHandler(ingestSvc, database, files, extractor, logger)))

	// Version history (migration 0015): every edit
	// through PUT .../{id} archives what it replaces, never deletes it. List/
	// read follow document_read visibility; restoring a past version is a
	// write (creator or admin/supervisor), enforced by Update itself.
	mux.Handle("GET /api/v1/documents/{id}/versions", protected(documentVersionsHandler(ingestSvc, logger)))
	mux.Handle("GET /api/v1/documents/{id}/versions/{version}", protected(documentVersionHandler(ingestSvc, logger)))
	mux.Handle("POST /api/v1/documents/{id}/versions/{version}/restore", protected(documentVersionRestoreHandler(ingestSvc, logger)))
	// Purging archived versions is the one way history is ever removed: admin/
	// supervisor only, always audited. One version, or all up to ?up_to=N.
	mux.Handle("DELETE /api/v1/documents/{id}/versions", protected(documentVersionsPurgeHandler(ingestSvc, logger)))
	mux.Handle("DELETE /api/v1/documents/{id}/versions/{version}", protected(documentVersionPurgeHandler(ingestSvc, logger)))

	// Admin system overview: disk, database and file-store size.
	mux.Handle("GET /api/v1/admin/system", protected(systemOverviewHandler(database, logger)))
	// Admin audit-log view — same data as the MCP read_audit_log tool.
	mux.Handle("GET /api/v1/admin/audit", protected(auditListHandler(database, logger)))
	mux.Handle("GET /api/v1/admin/audit/{id}/change", protected(auditChangeHandler(database, ingestSvc, logger)))
	// Admin search-term statistics.
	mux.Handle("GET /api/v1/admin/search-stats", protected(searchStatsHandler(database, logger)))
	mux.Handle("GET /api/v1/admin/curator", protected(curatorHandler(database, curatorSvc, logger)))
	mux.Handle("GET /api/v1/admin/curator/twins", protected(curatorTwinsHandler(database, curatorSvc, logger)))
	mux.Handle("POST /api/v1/admin/curator/mutes", protected(curatorMuteHandler(database, logger)))
	mux.Handle("DELETE /api/v1/admin/curator/mutes/{kind}/{documentId}", protected(curatorUnmuteHandler(database, logger)))
	// Knowledge gaps: the candidates from the anonymous search log and the
	// decisions on them.
	mux.Handle("GET /api/v1/admin/curator/gaps", protected(curatorGapsHandler(database, curatorSvc, logger)))
	mux.Handle("POST /api/v1/admin/curator/gaps/decisions", protected(curatorGapDecideHandler(database, logger)))
	mux.Handle("DELETE /api/v1/admin/curator/gaps/decisions", protected(curatorGapUndecideHandler(database, logger)))
	mux.Handle("GET /api/v1/admin/audit-stats", protected(auditStatsHandler(database, logger)))
	// Backup status for the dashboard: reads the backup container's directory.
	mux.Handle("GET /api/v1/admin/backups", protected(backupsHandler(database, cfg.BackupDir, logger)))
	// Where backups are copied to off this server, and "copy now".
	// Credentials are sealed with KS_SECRETS_KEY; without it the box is nil and
	// the dashboard says so.
	secretBox, boxErr := backup.NewSecretBox(cfg.SecretsKey)
	if boxErr != nil && !errors.Is(boxErr, backup.ErrNoSecretsKey) {
		logger.Error("KS_SECRETS_KEY is invalid, storing backup credentials is disabled", "err", boxErr)
	}
	// Secrets an agent uses through TK without seeing them: managed from a web
	// session only, used by call_with_secret.
	secretsSvc, secretsErr := secrets.New(database, secretBox, cfg.OutboundCAFile)
	if secretsErr != nil {
		logger.Error("KS_OUTBOUND_CA_FILE unusable, requests with secrets trust the system roots only", "err", secretsErr)
		secretsSvc, _ = secrets.New(database, secretBox, "")
	}
	// Repository mirroring: Forgejo's push webhook, authenticated by its HMAC
	// signature (KS_GITDOCS_SECRET), not by a session or token.
	if syncer, err := gitdocs.New(gitdocs.Config{
		ForgejoURL: cfg.ForgejoURL, Token: cfg.ForgejoToken, Secret: cfg.GitDocsSecret,
		Department: cfg.GitDocsDept, Paths: cfg.GitDocsPaths, CAFile: cfg.OutboundCAFile,
	}, database, ingestSvc, auth.NewSigner(cfg.JWTSecret, cfg.JWTIssuer, cfg.TokenTTL), logger); err != nil {
		logger.Error("repository mirroring disabled", "err", err)
	} else {
		mux.Handle("POST /api/v1/hooks/forgejo", http.MaxBytesHandler(syncer.Handler(), 5<<20))
	}
	mux.Handle("GET /api/v1/secrets", protected(secretsListHandler(secretsSvc, logger)))
	mux.Handle("POST /api/v1/secrets", protected(secretCreateHandler(secretsSvc, logger)))
	mux.Handle("PATCH /api/v1/secrets/{id}", protected(secretUpdateHandler(secretsSvc, logger)))
	mux.Handle("DELETE /api/v1/secrets/{id}", protected(secretDeleteHandler(secretsSvc, logger)))
	mux.Handle("GET /api/v1/admin/backup-target", protected(backupTargetGetHandler(database, secretBox, logger)))
	mux.Handle("PUT /api/v1/admin/backup-target", protected(webOnly(backupTargetPutHandler(database, secretBox, logger))))
	mux.Handle("DELETE /api/v1/admin/backup-target", protected(webOnly(backupTargetDeleteHandler(database, logger))))
	mux.Handle("POST /api/v1/admin/backup-target/sync", protected(webOnly(backupTargetSyncHandler(database, logger))))
	// Messages to a webhook when something needs attention: the settings, a test
	// message and the last sends. The engine that sends them runs in the background
	// (NewNotifier, started by main).
	notifier := NewNotifier(cfg, logger, database)
	mux.Handle("GET /api/v1/admin/notifications", protected(notificationsGetHandler(database, secretBox, logger)))
	mux.Handle("PUT /api/v1/admin/notifications", protected(webOnly(notificationsPutHandler(database, secretBox, logger))))
	mux.Handle("DELETE /api/v1/admin/notifications", protected(webOnly(notificationsDeleteHandler(database, secretBox, logger))))
	mux.Handle("PUT /api/v1/admin/notifications/email", protected(webOnly(emailPutHandler(database, secretBox, logger))))
	mux.Handle("DELETE /api/v1/admin/notifications/email", protected(webOnly(emailDeleteHandler(database, secretBox, logger))))
	mux.Handle("POST /api/v1/admin/notifications/email/test", protected(emailTestHandler(database, secretBox, notifier, logger)))
	mux.Handle("POST /api/v1/admin/notifications/test", protected(notificationsTestHandler(database, secretBox, notifier, logger)))
	mux.Handle("GET /api/v1/admin/notifications/log", protected(notificationsLogHandler(database, logger)))

	// Installation settings (the approval switch). Read: everyone; change: admin.
	mux.Handle("GET /api/v1/settings", protected(settingsGetHandler(database, logger)))
	mux.Handle("PATCH /api/v1/settings", protected(settingsUpdateHandler(database, logger)))

	// The document's original file (when one was uploaded — see internal/ingest
	// File), streamed back through the same RLS as everything else.
	mux.Handle("GET /api/v1/documents/{id}/file", protected(documentFileHandler(database, files, logger)))

	// The rendered PDF preview (DOCX/XLSX/PPTX originals only — internal/convert),
	// for browsers that cannot show the original format inline.
	mux.Handle("GET /api/v1/documents/{id}/preview", protected(documentPreviewHandler(database, files, logger)))

	// Documents expiring soon — REST counterpart
	// to the MCP expiring_knowledge tool, same RLS-scoped query.
	mux.Handle("GET /api/v1/documents/expiring", protected(documentsExpiringHandler(database, logger)))

	// One page of the visible documents without a search term
	// — REST counterpart to the MCP list_knowledge
	// tool, same doclist query.
	mux.Handle("GET /api/v1/documents", protected(documentsListHandler(database, logger)))
	mux.Handle("GET /api/v1/documents/{id}", protected(documentGetHandler(database, logger)))
	mux.Handle("GET /api/v1/books", protected(booksHandler(database, logger)))
	mux.Handle("GET /api/v1/handbook", protected(handbookHandler()))
	mux.Handle("GET /api/v1/handbook/images/{name}", protected(handbookImageHandler()))

	// Scan import: files of one work read page by page into a document.
	importSvc := scanimport.New(database, files, extractor, ingestSvc, logger)
	mux.Handle("POST /api/v1/imports", protected(importCreateHandler(importSvc, logger)))
	mux.Handle("GET /api/v1/imports", protected(importsListHandler(importSvc, logger)))
	mux.Handle("GET /api/v1/imports/{id}", protected(importGetHandler(importSvc, logger)))
	mux.Handle("PATCH /api/v1/imports/{id}", protected(importConfigureHandler(importSvc, logger)))
	mux.Handle("DELETE /api/v1/imports/{id}", protected(importDeleteHandler(importSvc, logger)))
	mux.Handle("GET /api/v1/imports/{id}/text", protected(importTextHandler(importSvc, logger)))
	mux.Handle("POST /api/v1/imports/{id}/store", protected(importStoreHandler(importSvc, logger)))
	mux.Handle("GET /api/v1/imports/{id}/pages/{n}/image", protected(importImageHandler(importSvc, logger)))
	mux.Handle("PATCH /api/v1/imports/{id}/pages/{n}", protected(importPageHandler(importSvc, logger)))

	// MCP endpoint (Streamable HTTP) for MCP-capable clients (Claude and others).
	// Exposes the search_knowledge tool on the same search core as REST.
	// A nil graphClient must produce a nil mcp.Explorer, not a non-nil adapter
	// wrapping a nil *graph.Client — an interface holding a typed nil is never
	// itself nil in Go, which would silently break mcp.go's "explore == nil"
	// not-available check (it would instead always report zero results).
	var explorer mcp.Explorer
	if graphClient != nil {
		explorer = mcpGraphAdapter{db: database, graph: graphClient}
	}
	ingestAdapter := mcpIngestAdapter{db: database, svc: ingestSvc, logger: logger}
	groupAdapter := mcpGroupAdapter{db: database}
	deptAdapter := mcpDepartmentAdapter{db: database}
	expiryAdapter := mcpExpiryAdapter{db: database}
	auditAdapter := mcpAuditAdapter{db: database}
	listAdapter := mcpDocumentListAdapter{db: database}
	// Agent searches are counted in the search statistics as their own channel,
	// and their quality logged; the web interface's are handled
	// in searchHandler.
	mcpSearcher := recordingSearcher{
		inner: searchSvc,
		record: func(ctx context.Context, query string, results []search.Result) {
			recordSearchTerm(ctx, database, logger, searchstats.ChannelMCP, query)
			quality.Add(searchstats.ChannelMCP, query, results)
		},
	}
	mcpSrv := mcp.NewServer(
		mcpSearcher, ingestAdapter, ingestAdapter, ingestAdapter,
		groupAdapter, deptAdapter, explorer, ingestAdapter, expiryAdapter, auditAdapter, listAdapter, logger,
	)
	mcpSrv.SetOperator(mcpOperatorAdapter{db: database, backupDir: cfg.BackupDir, logger: logger})
	mcpSrv.SetCurator(mcpCuratorAdapter{db: database, curator: curatorSvc, logger: logger})
	if files != nil {
		mcpSrv.SetFileReader(mcpFileAdapter{db: database, files: files, extractor: extractor, logger: logger})
	}
	mcpSrv.SetAdministrator(mcpAdminAdapter{db: database, users: userSvc, logger: logger})
	mcpSrv.SetMemory(newMCPMemoryAdapter(database, cfg.MemoryTTLDays, logger))
	mcpSrv.SetProjects(mcpProjectAdapter{svc: project.New(database), logger: logger})
	mcpSrv.SetSecrets(mcpSecretsAdapter{svc: secretsSvc, logger: logger})
	taskSvc := tasks.New(database)
	taskAdapter := mcpTasksAdapter{svc: taskSvc, logger: logger}
	mcpSrv.SetBooks(mcpBooksAdapter{db: database})
	mcpSrv.SetRoleReader(mcpRoleAdapter{db: database})
	mcpSrv.SetToolViews(mcpToolViewsAdapter{db: database})
	mcpSrv.SetImports(mcpImportsAdapter{svc: scanimport.New(database, files, extractor, ingestSvc, logger)})
	// Task lists in the web interface: progress, answering parked tasks, closing.
	mux.Handle("GET /api/v1/task-lists", protected(taskListsHandler(taskSvc, logger)))
	mux.Handle("GET /api/v1/task-lists/{id}", protected(taskListHandler(taskSvc, logger)))
	mux.Handle("POST /api/v1/task-lists/{id}/close", protected(taskListCloseHandler(taskSvc, logger)))
	mux.Handle("POST /api/v1/task-items/{id}/answer", protected(taskAnswerHandler(taskSvc, logger)))
	if ticketSvc, err := tickets.New(database, logger, cfg.YouTrackURL, cfg.YouTrackToken, cfg.OutboundCAFile); err != nil {
		logger.Error("tickets unavailable", "err", err)
	} else {
		mcpSrv.SetTickets(mcpTicketsAdapter{svc: ticketSvc, logger: logger})
		taskAdapter.tickets = ticketSvc
	}
	mcpSrv.SetTasks(taskAdapter)
	mux.Handle("/mcp", protected(mcpHandler(mcpSrv, logger, rl)))

	// Provider-agnostic REST retrieval endpoint for non-MCP clients
	// (e.g. ChatGPT/Gemini tool calling) and the web frontend. Hybrid search
	// (vector + full-text, RRF) under the caller's RLS context.
	mux.Handle("POST /api/v1/search", protected(searchHandler(database, searchSvc, quality, logger)))

	// GraphRAG multi-hop traversal (internal/graph) — REST counterpart to the
	// MCP explore_relationships tool, same RLS-filtered exploreRelated core.
	mux.Handle("POST /api/v1/graph/explore", protected(graphExploreHandler(database, graphClient, logger)))
	// The relations of one document, both directions, for its page.
	mux.Handle("GET /api/v1/documents/{id}/relations", protected(documentRelationsHandler(database, graphClient, logger)))

	// The web frontend (embedded SPA, internal/webui) — registered last/least
	// specific ("/" as a catch-all), so every /api/*, /mcp and /healthz route
	// above still wins for its own path; this only ever sees what nothing
	// else matched.
	// What nothing under /api or /mcp matched is an error of the caller, not a
	// page: JSON 404 (or 405), not the app shell.
	registerUnknownEndpoints(mux)
	mux.Handle("/", webui.Handler())

	return &http.Server{
		Addr:    cfg.Addr,
		Handler: withSecurityHeaders(cfg.CookieSecure, withLogging(logger, rejectNUL(mux))),
		// No ReadTimeout/WriteTimeout: uploads and streamed downloads are
		// long. The header timeout alone stops a client that opens
		// connections and never finishes a request line (slowloris).
		ReadHeaderTimeout: 15 * time.Second,
	}
}

// meHandler returns the authenticated user's profile as seen under their own
// RLS context. If the profile row is not visible (e.g. no profile yet), it
// answers 404 rather than leaking whether the row exists.
func meHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok { // requireAuth guarantees this; guard anyway.
			unauthorized(w)
			return
		}

		type profile struct {
			UserID      string `json:"user_id"`
			DisplayName string `json:"display_name"`
			FirstName   string `json:"first_name"`
			LastName    string `json:"last_name"`
			Role        string `json:"role"`
			// Language is the person's own choice; null means they follow the
			// installation default (settings.default_language).
			Language *string `json:"language"`
		}
		var p profile

		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			return tx.QueryRow(r.Context(), `
				select p.user_id::text, coalesce(p.display_name, ''),
				       coalesce(p.first_name, ''), coalesce(p.last_name, ''), p.role, p.language
				from public.profiles p
				where p.user_id = auth.uid()
			`).Scan(&p.UserID, &p.DisplayName, &p.FirstName, &p.LastName, &p.Role, &p.Language)
		})
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, errProfileNotFound)
			return
		}
		if err != nil {
			logger.Error("me query failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, p)
	}
}

// meUpdateBody is the JSON body for PATCH /api/v1/me. Deliberately only ever
// display_name — there is no self-service path to change one's own role, by
// construction (see meUpdateHandler).
type meUpdateBody struct {
	// Both optional: an absent field is left unchanged. Language "" clears the
	// person's choice (follow the installation default); otherwise a supported
	// language code.
	DisplayName *string `json:"display_name"`
	Language    *string `json:"language"`
}

// meUpdateHandler lets any signed-in person change their OWN display name —
// unlike userUpdateHandler (admin-only, any user's role/name), this calls
// knowledge.update_own_display_name (migration 0006), a SECURITY DEFINER
// function whose body only ever touches display_name for auth.uid(). That is
// what makes this safe to leave open to everyone: the request body only carries
// a name (DisallowUnknownFields rejects anything else), and even a hand-crafted
// call to the underlying SQL function could not touch a caller's role — the
// function does not accept it as an argument.
func meUpdateHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok { // requireAuth guarantees this; guard anyway.
			unauthorized(w)
			return
		}

		var body meUpdateBody
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<16))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, errInvalidJSON)
			return
		}

		if body.Language != nil && *body.Language != "" && !validLanguage(*body.Language) {
			writeError(w, http.StatusBadRequest, errLanguageInvalid, errParams{"allowed": strings.Join(supportedLanguages, ", ")})
			return
		}

		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			if body.DisplayName != nil {
				if _, err := tx.Exec(r.Context(), `select knowledge.update_own_display_name($1)`, *body.DisplayName); err != nil {
					return err
				}
			}
			if body.Language != nil {
				if _, err := tx.Exec(r.Context(), `select knowledge.update_own_language($1)`, *body.Language); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			logger.Error("own profile update failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func withLogging(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		logger.Info("request", "method", r.Method, "path", r.URL.Path)
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
