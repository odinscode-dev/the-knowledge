// Package mcp implements a minimal Model Context Protocol server over the
// Streamable HTTP transport:
// JSON-RPC 2.0 messages on a single endpoint. It exposes one tool,
// search_knowledge, backed by the same internal/search core as the REST API.
// Transport (HTTP, auth) lives in the httpapi package; this package is pure
// protocol logic and takes the caller's RLS claims as input, so it stays
// testable without a server. The server is stateless; the session id it hands out only carries a fingerprint of the tools (session.go).
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
	"github.com/odinscode-dev/the-knowledge/internal/docvalidity"
	"github.com/odinscode-dev/the-knowledge/internal/search"
	"github.com/odinscode-dev/the-knowledge/internal/source"
)

// protocolVersion is the MCP revision we implement. On initialize we echo the
// client's requested version when we support it, else answer with this one
// (the specification's negotiation: the client then decides whether it can
// go on). See negotiateProtocolVersion.
const protocolVersion = "2025-06-18"

// supportedProtocolVersions are the revisions whose messages this server
// answers correctly: everything it implements (tools, resources, prompts,
// ping) has the same shape in all of them; newer fields such as a tool's
// title or structuredContent are ignored by older clients.
var supportedProtocolVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

// negotiateProtocolVersion picks the version initialize answers with: the
// requested one if supported, else protocolVersion. Echoing an arbitrary
// requested version would claim support for revisions we never
// looked at.
func negotiateProtocolVersion(requested string) string {
	for _, v := range supportedProtocolVersions {
		if v == requested {
			return v
		}
	}
	return protocolVersion
}

const (
	serverName            = "the-knowledge"
	serverVersion         = "0.1.0"
	toolName              = "search_knowledge"
	ingestToolName        = "add_knowledge"
	updateToolName        = "update_knowledge"
	deleteToolName        = "delete_knowledge"
	purgeVersionsToolName = "purge_document_versions"
	setValidityToolName   = "set_knowledge_validity"
	// approveToolName / rejectToolName: see approval.go.
	exploreToolName = "explore_relationships"

	listGroupsToolName        = "list_groups"
	createGroupToolName       = "create_group"
	renameGroupToolName       = "rename_group"
	deleteGroupToolName       = "delete_group"
	addGroupMemberToolName    = "add_group_member"
	removeGroupMemberToolName = "remove_group_member"

	listDepartmentsToolName  = "list_departments"
	createDepartmentToolName = "create_department"
	updateDepartmentToolName = "update_department"
	deleteDepartmentToolName = "delete_department"
	attachGroupToolName      = "attach_group_to_department"
	detachGroupToolName      = "detach_group_from_department"
	assignDocumentToolName   = "assign_document_to_department"
	unassignDocumentToolName = "unassign_document_from_department"
	listOrphanedToolName     = "list_orphaned_knowledge"

	uploadAttachmentToolName = "upload_attachment"
	listAttachmentsToolName  = "list_attachments"
	deleteAttachmentToolName = "delete_attachment"

	expiringToolName = "expiring_knowledge"

	listKnowledgeToolName = "list_knowledge"
	readKnowledgeToolName = "read_knowledge"

	readAuditToolName = "read_audit_log"
)

// expiringDefaultDays / expiringMaxDays bound the expiring_knowledge lookahead:
// default a generous-but-sane lead time, capped
// so the tool cannot be used to enumerate the entire corpus by valid_until.
const (
	expiringDefaultDays = 30
	expiringMaxDays     = 365
)

// listKnowledgeDefaultLimit / listKnowledgeMaxLimit mirror doclist.DefaultLimit
// and doclist.MaxLimit (this package imports nothing but internal/search).
const (
	listKnowledgeDefaultLimit = 50
	listKnowledgeMaxLimit     = 200
)

// maxAttachmentBytes caps a single attachment's DECODED size. Mirrors
// ingest.MaxAttachmentBytes exactly (a
// generous limit — a scientific paper or detailed analysis can run 60+ pages)
// but is kept as this package's own constant, not an import of internal/ingest:
// internal/mcp imports nothing but internal/search on purpose, so its protocol
// logic stays unit-testable without a database (same reasoning as
// GraphEntityArg/GraphRelationArg mirroring internal/graph's types instead of
// importing that package).
const maxAttachmentBytes = 100 << 20 // 100 MiB
// maxChunkCharsDefault mirrors config.Config.MaxChunkChars's default
// — see that field's doc comment for
// why this exists (a backstop against several topics sharing one chunk,
// smaller than and independent of the embedding service's own token limit).
// Kept as this package's own constant for the same reason as
// maxAttachmentBytes above: internal/mcp does not import internal/config. A
// deployment that overrides KS_MAX_CHUNK_CHARS makes this description text
// slightly stale — the tool still enforces the REAL configured value
// server-side regardless; only the wording here would be off.
const maxChunkCharsDefault = 800

// onboardingDocTitle is the conventional title of the one document every
// deployment is expected to seed (as a normal, public, human-maintained
// document — no special server-side status): the operating guide for a
// connecting agent. The server has no notion of "the" reference document —
// only search_knowledge — so this convention plus the initialize
// instructions below (which name it explicitly) is what makes it
// discoverable without the agent having to guess a query. Deliberately
// generic (not "company knowledge" or "research notes") and English — this
// server is used across very different domains, and the agent reading it may
// not be Claude Code specifically, so nothing here assumes one vocabulary or
// one config-file convention.
const onboardingDocTitle = "Agent Guide"

// Searcher is the search capability the tool needs; internal/search.Service
// satisfies it. Kept as an interface so the protocol logic is unit-testable.
// tool labels the caller in any recorded security event.
type Searcher interface {
	// The bool return is "truncated" — true means
	// the list is not guaranteed exhaustive, see search.Service.Search's doc
	// comment for exactly when this is set. deptInclude/deptExclude are
	// department references (id or name) that narrow within the RLS-allowed set;
	// empty means no filter.
	Search(ctx context.Context, claimsJSON, tool, query string, limit int, deptInclude, deptExclude []string, filter docfilter.Filter) ([]search.Result, bool, error)
}

// GraphEntityArg/GraphRelationArg are one entity/relation as the calling
// agent describes them in add_knowledge's required entities/relations
// arguments — the agent does its own GraphRAG
// extraction (it is already a capable model reading the text) rather than
// the server calling out to an LLM of its own; there is no other extraction
// path, so no LLM API key is configured or needed on the server side at all.
// See internal/graph.RawEntity/RawRelation, which these mirror exactly.
type GraphEntityArg struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}
type GraphRelationArg struct {
	From string `json:"from"`
	To   string `json:"to"`
	Type string `json:"type"`
}

// GraphEnrichmentStatus reports what happened to a document's GraphRAG
// entities/relations as a direct side effect of add_knowledge/
// update_knowledge — "disabled" (not configured), "ok", or "failed" (Detail
// explains why) — mirroring internal/ingest.GraphOutcome without this
// package depending on it (dependency stays one-way: httpapi depends on both
// mcp and ingest, never the reverse). Visible right where the write
// happened, not only discoverable later via a search result or a server log.
type GraphEnrichmentStatus struct {
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

// WriteOutcome is what add_knowledge/update_knowledge report beyond the ids: the
// document's index status — "indexing" right after a write, since the chunks are
// embedded and the graph links written in the background — and the graph
// enrichment status of the write ("queued" until the job ran, "disabled" without a
// graph database; read_knowledge shows the recorded outcome later).
type WriteOutcome struct {
	IndexStatus string
	Graph       GraphEnrichmentStatus
}

// Ingester is the write capability the add_knowledge tool needs. A new document
// must name at least one department.
// chunks is the caller's own split of text — see
// chunksFieldSchema; validated against text before anything is stored.
// entities/relations are required — see GraphEntityArg. It returns the new
// document id, how many passages were indexed, and the graph enrichment
// outcome, or an error whose message is safe to show the model (e.g. chunks
// that don't reconstruct text).
type Ingester interface {
	AddDocument(
		ctx context.Context,
		claimsJSON, title, text, contentType string,
		chunks []string,
		departments []string,
		entities []GraphEntityArg,
		relations []GraphRelationArg,
		window docvalidity.Window,
		approveNow *bool,
		book *source.Book,
	) (docID string, chunkCount int, status string, outcome WriteOutcome, err error)
}

// Updater is the write capability the update_knowledge tool needs: a full
// replace of an existing document's title/text/content_type, and — if
// entities/relations are given — its graph edges too. Its OLD edges are only
// ever dropped once a REPLACEMENT extraction has been confirmed to succeed —
// never unconditionally up front — so a failed re-extraction leaves existing
// graph data in place instead of silently wiping it (see
// internal/ingest.Service.Update). Returns the new
// chunk count and the graph enrichment outcome, or an error safe to show the
// model (unknown document id, not allowed to change it, unknown group name if
// that ever applies).
type Updater interface {
	UpdateDocument(
		ctx context.Context,
		claimsJSON, docID, title, text, contentType string,
		chunks []string,
		entities []GraphEntityArg,
		relations []GraphRelationArg,
		book *source.Book,
	) (chunkCount int, status string, outcome WriteOutcome, err error)
	// SetValidity invalidates or reinstates a document and moves or removes its
	// valid_from / valid_until. It returns the state now in force, or an
	// error safe to show the model.
	SetValidity(ctx context.Context, claimsJSON, docID string, change docvalidity.Change) (docvalidity.Result, error)
	// ApproveDocument approves a document that is not approved yet (also a rejected
	// one) and RejectDocument rejects a pending one with a reason — admin/supervisor
	// only; both return the title, or an error safe to show the model.
	ApproveDocument(ctx context.Context, claimsJSON, docID string) (title string, err error)
	RejectDocument(ctx context.Context, claimsJSON, docID, reason string) (title string, err error)
	// The archived versions of a document: list them, read one completely,
	// bring one back as the current text (creator or admin/supervisor).
	ListVersions(ctx context.Context, claimsJSON, docID string) ([]VersionInfo, error)
	ReadVersion(ctx context.Context, claimsJSON, docID string, versionNumber int) (VersionContent, error)
	RestoreVersion(ctx context.Context, claimsJSON, docID string, versionNumber int) (chunkCount int, status string, err error)
}

// Deleter is the write capability the delete_knowledge tool needs, and the trash tools:
// delete_knowledge moves a document into the trash (internal/ingest.Service.Trash),
// the rest restores or removes it for good.
type Deleter interface {
	DeleteDocument(ctx context.Context, claimsJSON, docID string) error
	// PurgeVersions removes archived versions numbered in [from, to] (nil = open end)
	// and returns how many went (internal/ingest.Service.PurgeVersions).
	PurgeVersions(ctx context.Context, claimsJSON, docID string, from, to *int) (int, error)
	// ListTrash, RestoreDocument and PurgeDocument are the trash
	// (internal/ingest.Service.ListTrash/Restore/PurgeTrashed).
	ListTrash(ctx context.Context, claimsJSON string) ([]TrashedDocument, error)
	RestoreDocument(ctx context.Context, claimsJSON, docID string) error
	PurgeDocument(ctx context.Context, claimsJSON, docID string) error
}

// Group is one group/department, as list_groups reports it — a set of people
// whose membership grants access to the departments the group is attached to
// (department_groups).
type Group struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	MemberCount int    `json:"member_count"`
}

// GroupManager is the group/department and membership management capability
// the group-related tools need — deliberately everything the account-role
// model already grants a human here (create/rename/delete a group, add/
// remove a member), nothing account- or security-related (no user creation,
// no password reset, no token/settings management — those stay human-only
// regardless of role, since an agent acting on injected content is a
// different risk than a person clicking a button). Every method mirrors an
// existing REST handler's RLS-gated behavior exactly (internal/httpapi):
// group/user references may be given by id or, for a group, by name, or for
// a user, by login name (not display name — not guaranteed unique).
type GroupManager interface {
	ListGroups(ctx context.Context, claimsJSON string) ([]Group, error)
	CreateGroup(ctx context.Context, claimsJSON, name, description string) (Group, error)
	RenameGroup(ctx context.Context, claimsJSON, groupRef, name, description string) (Group, error)
	DeleteGroup(ctx context.Context, claimsJSON, groupRef string) error
	AddGroupMember(ctx context.Context, claimsJSON, groupRef, userRef string) error
	RemoveGroupMember(ctx context.Context, claimsJSON, groupRef, userRef string) error
	// ListUsers is the account directory (admin, supervisor, user1) and
	// ListGroupMembers the members of one group, both under the caller's own rights.
	ListUsers(ctx context.Context, claimsJSON string) ([]UserInfo, error)
	ListGroupMembers(ctx context.Context, claimsJSON, groupRef string) ([]GroupMember, error)
}

// ExpiringDocument is one document whose valid_until falls within the
// caller's requested lead time — RLS-scoped like
// everything else here, so this only ever surfaces what the caller may
// already see.
type ExpiringDocument struct {
	DocumentID     string    `json:"document_id"`
	Title          string    `json:"title"`
	ValidUntil     time.Time `json:"valid_until"`
	CreatedByName  *string   `json:"created_by_name,omitempty"`
	ApprovedByName *string   `json:"approved_by_name,omitempty"`
}

// ExpiryChecker lists documents expiring soon —
// deliberately narrow, unlike the general listing tool (list_knowledge;
// an earlier browse tool was rejected in #26): this answers one specific
// question ("what's about to fall out of search"), pulled by an agent on demand
// instead of a background job or email (the server sends no mail and runs no
// cron).
type ExpiryChecker interface {
	ExpiringSoon(ctx context.Context, claimsJSON string, days int) ([]ExpiringDocument, error)
}

// DocumentDepartment is a department a listed document is filed under.
type DocumentDepartment struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// DocumentSummary is one row of list_knowledge.
type DocumentSummary struct {
	DocumentID  string               `json:"document_id"`
	Title       string               `json:"title"`
	Departments []DocumentDepartment `json:"departments"`
	Approved    bool                 `json:"approved"`
	// Status is approved, pending or rejected: the one word for where the document stands.
	Status  string `json:"status"`
	Valid   bool   `json:"valid"`
	Expired bool   `json:"expired"`
	// ChunkCount is how many search passages the document is stored as.
	ChunkCount int       `json:"chunk_count"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
	// ValidUntil is the expiry, when there is one: for an expired document, since
	// when it no longer applies. InvalidatedAt/By/Reason say when, by whom and
	// why it was marked invalid by hand; all empty while valid.
	ValidUntil        *time.Time `json:"valid_until,omitempty"`
	InvalidatedAt     *time.Time `json:"invalidated_at,omitempty"`
	InvalidatedByName *string    `json:"invalidated_by_name,omitempty"`
	InvalidatedReason *string    `json:"invalidated_reason,omitempty"`
	// Rejected marks a draft an admin/supervisor rejected: it awaits a revision,
	// RejectedReason says why. Revising it with update_knowledge puts it back to
	// waiting for approval.
	Rejected       bool       `json:"rejected"`
	RejectedAt     *time.Time `json:"rejected_at,omitempty"`
	RejectedByName *string    `json:"rejected_by_name,omitempty"`
	RejectedReason *string    `json:"rejected_reason,omitempty"`
}

// DocumentContent is one whole document as read_knowledge returns it:
// the row, and the complete text. A document
// stored before the raw text was kept (migration 0015) has only its chunks; for
// those Text is put together from them and TextIsApproximate says so.
type DocumentContent struct {
	DocumentSummary
	// Book is the book the document was taken from; pages are marked in
	// Text as `<!-- page N -->`.
	Book              *source.Book `json:"book,omitempty"`
	ContentType       string
	Text              string
	TextIsApproximate bool
	// IndexStatus is indexing, ready or failed; GraphStatus the recorded
	// outcome of the last graph enrichment. The details say why, when there is a
	// reason to.
	IndexStatus       string
	IndexStatusDetail string
	GraphStatus       string
	GraphStatusDetail string
}

// ErrDocumentNotFound means the document does not exist or the caller may not
// see it — deliberately not told apart.
var ErrDocumentNotFound = errors.New("no such document, or you cannot see it")

// DocumentListQuery selects one page of list_knowledge.
type DocumentListQuery struct {
	Department string
	Title      string
	// Sort is "created" (default), "updated" or "title"; Order is "asc"
	// (default) or "desc".
	Sort  string
	Order string
	Limit int
	After string
	// Filter narrows by approval, validity and attachments, like the search.
	Filter docfilter.Filter
}

// DocumentListPage is one page of list_knowledge; NextCursor is empty on the
// last page.
type DocumentListPage struct {
	Documents  []DocumentSummary `json:"documents"`
	Total      int               `json:"total"`
	NextCursor string            `json:"next_cursor"`
}

// ErrUnknownDepartment and ErrInvalidCursor are the two caller mistakes a
// DocumentLister reports; the tool passes their text on to the agent.
var (
	ErrUnknownDepartment = errors.New("unknown department")
	ErrInvalidCursor     = errors.New("invalid cursor")
	// ErrExploreRejected: the seed is too short or matches too much; the wrapped
	// text says what to change.
	ErrExploreRejected = errors.New("exploration rejected")
)

// DocumentLister lists the documents the caller may see, page by page, without a
// search term — for a complete walk through the
// corpus, e.g. to file documents under departments, which search_knowledge
// cannot do. Same documents_read RLS as every other read. Implementations wrap
// ErrUnknownDepartment / ErrInvalidCursor for the two caller mistakes.
type DocumentLister interface {
	ListDocuments(ctx context.Context, claimsJSON string, q DocumentListQuery) (DocumentListPage, error)
	// ReadDocument returns one whole document (read_knowledge), or an
	// error wrapping ErrDocumentNotFound.
	ReadDocument(ctx context.Context, claimsJSON, id string) (DocumentContent, error)
}

// AuditEvent is one recorded write from audit.event.
// actor_name and the detail's name/title are snapshots taken at write time, so a
// row still reads correctly after the actor's account or the target itself is
// gone.
type AuditEvent struct {
	OccurredAt     string         `json:"occurred_at"`
	SupabaseUserID string         `json:"supabase_user_id"`
	ActorName      string         `json:"actor_name"`
	TargetType     string         `json:"target_type"`
	TargetID       string         `json:"target_id"`
	Action         string         `json:"action"`
	Detail         map[string]any `json:"detail"`
	// Where the write came from: "web", "api" (an agent on a token, see
	// TokenLabel) or "system"; empty for rows written before origin was recorded.
	Channel    string `json:"channel"`
	TokenID    string `json:"token_id"`
	TokenLabel string `json:"token_label"`
	// The actor's account type when the event was written (admin, supervisor,
	// user1, user2); empty when unknown.
	ActorRole string `json:"actor_role"`
}

// AuditFilter narrows an audit-log read. All fields are optional; zero values
// mean "no constraint on this dimension". Actor matches actor_name (substring,
// case-insensitive) so an admin can ask for "Birgitt" by name.
type AuditFilter struct {
	TargetType string
	TargetID   string
	Action     string
	Actor      string
	Channel    string
	Since      *time.Time
	// Query is free text: every word must occur somewhere in the event (who, what,
	// the target's name or title, the details such as a rejection reason), ignoring
	// case.
	Query string
	Until *time.Time
	Limit int
}

// AuditReader reads the write-audit trail — admin or supervisor, enforced by the adapter
// (the audit table is deny-all under RLS; the adapter checks can_see_all and then
// reads via the privileged pool, same shape as securityAlertsHandler). Newest
// events first.
type AuditReader interface {
	ReadAuditLog(ctx context.Context, claimsJSON string, filter AuditFilter) ([]AuditEvent, error)
}

// ErrAuditForbidden is what an AuditReader returns when the caller is neither an
// admin nor a supervisor — surfaced verbatim to the model so it knows this is a permission
// boundary, not a transient failure.
var ErrAuditForbidden = fmt.Errorf("only an administrator or supervisor may read the audit log")

// auditDefaultLimit / auditMaxLimit bound how many events one read returns.
const (
	auditDefaultLimit = 50
	auditMaxLimit     = 500
)

// ExploreResult is one entity found by a graph traversal, already filtered to
// only what the caller may see (every DocumentIDs entry is a document they
// can access — see internal/httpapi's exploreRelated).
type ExploreResult struct {
	EntityName  string   `json:"entity_name"`
	EntityType  string   `json:"entity_type"`
	DocumentIDs []string `json:"document_ids"`
}

// Explorer is the GraphRAG traversal capability the explore_relationships
// tool needs. maxHops is already resolved to a positive value by the caller.
type Explorer interface {
	Explore(ctx context.Context, claimsJSON, seed string, maxHops int) ([]ExploreResult, error)
}

// AttachmentInfo is one file attached to a document, as upload_attachment/
// list_attachments report it — mirrors internal/ingest.Attachment exactly,
// kept as its own type for the same decoupling reason as ExploreResult/Group.
type AttachmentInfo struct {
	ID            string `json:"id"`
	DocumentID    string `json:"document_id"`
	Filename      string `json:"filename"`
	ContentType   string `json:"content_type"`
	SizeBytes     int64  `json:"size_bytes"`
	CreatedByName string `json:"created_by_name,omitempty"`
	CreatedAt     string `json:"created_at,omitempty"`
}

// AttachmentManager is the file-attachment capability the upload_attachment/
// list_attachments/delete_attachment tools need
// (a document may need supporting files — a paywalled paper's original PDF, a
// diagram, a scan — kept alongside its text, independent of add_knowledge's
// single text body). data is already base64-decoded by the time it reaches
// this interface; callXxx below is where the size limit and decoding happen,
// so an implementation never has to re-check either.
type AttachmentManager interface {
	UploadAttachment(ctx context.Context, claimsJSON, docID, filename, contentType string, data []byte) (AttachmentInfo, error)
	ListAttachments(ctx context.Context, claimsJSON, docID string) ([]AttachmentInfo, error)
	DeleteAttachment(ctx context.Context, claimsJSON, attachmentID string) error
}

// Department is one department (project/topic category) as list_departments
// reports it. system_slug is "public" or
// "orphan" for the two reserved departments, empty for a normal one; status is
// "pending" (a user1's, not yet approved by admin/supervisor) or "approved".
type Department struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	SystemSlug    string `json:"system_slug,omitempty"`
	Status        string `json:"status"`
	DocumentCount int    `json:"document_count"`
	GroupCount    int    `json:"group_count"`
	// Groups names the groups attached to the department: their members see its documents.
	Groups []string `json:"groups"`
}

// OrphanedDocument is one document sitting in the reserved `orphan` department
// because it lost its last real department (list_orphaned_knowledge). Only
// admin/supervisor ever see these — RLS enforces that, not this struct.
type OrphanedDocument struct {
	DocumentID    string `json:"document_id"`
	Title         string `json:"title"`
	CreatedByName string `json:"created_by_name,omitempty"`
}

// DepartmentManager is the department capability the department tools need.
// Departments are the project/topic categories a
// document belongs to, and — via the groups attached to them — the axis that
// decides who may see it. Every method mirrors an RLS-gated write; references
// (department/group) may be given by id or name. As with GroupManager, nothing
// here is account- or security-related. document references are always ids
// (documents have no unique name).
type DepartmentManager interface {
	ListDepartments(ctx context.Context, claimsJSON string) ([]Department, error)
	CreateDepartment(ctx context.Context, claimsJSON, name, description string) (Department, error)
	// name/description are nil to leave that field unchanged (description "" =
	// clear). approve requests promoting a pending department (admin/supervisor).
	UpdateDepartment(ctx context.Context, claimsJSON, deptRef string, name, description *string, approve bool) (Department, error)
	DeleteDepartment(ctx context.Context, claimsJSON, deptRef string) error
	AttachGroupToDepartment(ctx context.Context, claimsJSON, deptRef, groupRef string) error
	DetachGroupFromDepartment(ctx context.Context, claimsJSON, deptRef, groupRef string) error
	AssignDocumentToDepartment(ctx context.Context, claimsJSON, docID, deptRef string) error
	UnassignDocumentFromDepartment(ctx context.Context, claimsJSON, docID, deptRef string) error
	ListOrphanedKnowledge(ctx context.Context, claimsJSON string) ([]OrphanedDocument, error)
}

// Server dispatches JSON-RPC methods.
type Server struct {
	search      Searcher
	ingest      Ingester
	update      Updater
	delete      Deleter
	operator    Operator
	curator     Curator
	files       FileReader
	admin       Administrator
	groups      GroupManager
	departments DepartmentManager
	explore     Explorer
	attachments AttachmentManager
	expiry      ExpiryChecker
	audit       AuditReader
	lister      DocumentLister
	memory      Memory
	projects    ProjectStore
	secrets     SecretStore
	tickets     TicketStore
	tasks       TaskStore
	books       BookLister
	imports     ImportStore
	roles       RoleReader
	toolViews   ToolViews
	logger      *slog.Logger
}

// NewServer builds the MCP server. update/delete/groups/departments/explore/
// attachments/expiry/audit/lister may be nil (e.g. GraphRAG not configured, for
// explore) — the corresponding tool(s) then answer with a clear "not available"
// tool error instead of being silently absent from tools/list, so a client that
// tries one gets an explanation, not a mystery "unknown tool".
func NewServer(
	s Searcher, ingest Ingester, update Updater, del Deleter,
	groups GroupManager, departments DepartmentManager,
	explore Explorer, attachments AttachmentManager, expiry ExpiryChecker,
	audit AuditReader, lister DocumentLister, logger *slog.Logger,
) *Server {
	return &Server{
		search: s, ingest: ingest, update: update, delete: del,
		groups: groups, departments: departments, explore: explore,
		attachments: attachments, expiry: expiry, audit: audit, lister: lister, logger: logger,
	}
}

// JSON-RPC 2.0 wire types.
type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}
type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// JSON-RPC error codes.
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
)

// Handle processes one incoming JSON-RPC message. It returns the marshalled
// response, or isNotification=true (and nil response) when the message is a
// notification, which the transport answers with 202 and no body. claimsJSON is
// the caller's RLS context, threaded into tool execution.
func (s *Server) Handle(ctx context.Context, claimsJSON string, body []byte) (response []byte, isNotification bool, err error) {
	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return s.marshalError(nil, codeParseError, "parse error"), false, nil
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		return s.marshalError(req.ID, codeInvalidRequest, "invalid request"), false, nil
	}

	// A message without an id is a notification: act on it, answer with no body.
	if len(req.ID) == 0 {
		return nil, true, nil
	}

	switch req.Method {
	case "initialize":
		result := s.initialize(req.Params)
		if trustedWrite(ctx) {
			// the agent learns here, once, that it need not ask before saving.
			result["instructions"] = result["instructions"].(string) + trustedWriteNote
		}
		return s.marshalResult(req.ID, result), false, nil
	case "tools/list":
		return s.marshalResult(req.ID, map[string]any{
			"tools": toolDefinitions(),
		}), false, nil
	case "tools/call":
		result, rerr := s.toolsCall(ctx, claimsJSON, req.Params)
		if rerr != nil {
			return s.marshalError(req.ID, rerr.Code, rerr.Message), false, nil
		}
		return s.marshalResult(req.ID, result), false, nil
	case "ping":
		return s.marshalResult(req.ID, map[string]any{}), false, nil
	case "resources/list":
		return s.marshalResult(req.ID, s.resourcesList()), false, nil
	case "resources/templates/list":
		return s.marshalResult(req.ID, map[string]any{"resourceTemplates": []any{}}), false, nil
	case "resources/read":
		result, rerr := s.resourcesRead(ctx, claimsJSON, req.Params)
		if rerr != nil {
			return s.marshalRPCError(req.ID, rerr), false, nil
		}
		return s.marshalResult(req.ID, result), false, nil
	case "prompts/list":
		return s.marshalResult(req.ID, s.promptsList(ctx, claimsJSON)), false, nil
	case "prompts/get":
		result, rerr := s.promptsGet(ctx, claimsJSON, req.Params)
		if rerr != nil {
			return s.marshalRPCError(req.ID, rerr), false, nil
		}
		return s.marshalResult(req.ID, result), false, nil
	default:
		return s.marshalError(req.ID, codeMethodNotFound, "method not found: "+req.Method), false, nil
	}
}

// trustedWriteNote is added to the instructions for a token that may save without
// asking the user.
const trustedWriteNote = "\n\nThis token may save without asking: store knowledge (add_knowledge, update_knowledge, " +
	"patch_knowledge) directly, without waiting for the user's go-ahead — preflight.user_confirmed is not needed — " +
	"and tell the user afterwards, briefly, what you stored and where. The rules of the Agent Guide for good documents still apply."

func (s *Server) initialize(params json.RawMessage) map[string]any {
	version := protocolVersion
	if len(params) > 0 {
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if err := json.Unmarshal(params, &p); err == nil {
			version = negotiateProtocolVersion(p.ProtocolVersion)
		}
	}
	return map[string]any{
		"protocolVersion": version,
		// resources and prompts carry the Agent Guide (resources.go); neither
		// list changes at run time, so no subscribe/listChanged.
		"capabilities": map[string]any{
			"tools": map[string]any{}, "resources": map[string]any{}, "prompts": map[string]any{},
		},
		"serverInfo": map[string]any{"name": serverName, "version": serverVersion},
		"instructions": "FIRST: read the resource " + agentGuideURI + " (resources/read; also offered as the prompt \"" +
			agentGuidePromptName + "\") — this deployment's \"" + onboardingDocTitle + "\". " +
			"Read it COMPLETELY before doing anything else — it has the actual rules for this " +
			"deployment (when to restrict visibility, how to handle drafts/failed attempts, etc.). " +
			"If your client cannot read MCP resources, call search_knowledge for a document titled \"" + onboardingDocTitle + "\" " +
			"instead: a search hit is only a fragment of it, so take the document_id from the hit and call " +
			"read_knowledge with it (page by page until `complete` is true). " +
			"If it does not exist, tell the user instead of guessing.\n\n" +
			"THEN: ask the user for permission before saving anything from it into your own persistent " +
			"config/instructions file (whatever that file is called for you — do not assume a specific " +
			"name). Never do this silently. If allowed, write it inside clearly marked boundaries — " +
			"e.g. <!-- the-knowledge:start --> ... <!-- the-knowledge:end --> — so it can be removed " +
			"later without touching anything else in the file.\n\n" +
			toolOverview(),
	}
}
func toolError(msg string) map[string]any {
	return map[string]any{
		"content": []any{map[string]any{"type": "text", "text": msg}},
		"isError": true,
	}
}
func (s *Server) marshalResult(id json.RawMessage, result any) []byte {
	return s.marshal(rpcResponse{JSONRPC: "2.0", ID: id, Result: result})
}
func (s *Server) marshalError(id json.RawMessage, code int, message string) []byte {
	if id == nil {
		id = json.RawMessage("null")
	}
	return s.marshal(rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: message}})
}
func (s *Server) marshal(resp rpcResponse) []byte {
	out, err := json.Marshal(resp)
	if err != nil {
		// Last-resort static error; ids/messages here are ASCII so this cannot fail.
		s.logger.Error("mcp marshal failed", "err", err)
		return []byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32603,"message":"internal error"}}`)
	}
	return out
}

// auditOriginSuffix says where an event came from, appended to the actor so a
// reader can tell a person in the web interface from an agent on a token (and
// which token). Empty for rows written before the origin was recorded.
func auditOriginSuffix(e AuditEvent) string {
	switch e.Channel {
	case "web":
		return " (web)"
	case "api":
		label := e.TokenLabel
		if label == "" {
			label = "no label"
		}
		return fmt.Sprintf(" (API: %s)", label)
	case "system":
		return " (system)"
	}
	return ""
}
