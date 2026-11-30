// Package ingest is the write path: it turns document text into an indexed,
// searchable document. Flow: chunk the text, then, inside ONE RLS-scoped
// transaction, insert the document row, its chunks (without vectors) and a job in
// the index queue (queue.go), and answer; the worker embeds the chunks via
// the embedding service and writes the graph links afterwards. Because the transaction runs as the authenticated
// user (db.WithUser), RLS decides whether the write is allowed — a caller may
// only restrict a document to groups they belong to (admin/supervisor: any).
// Extraction of binary formats (PDF/OCR) is handled upstream by internal/extract.
//
// A file upload's ORIGINAL bytes (File, below) are a separate concern from
// extracted TEXT: extraction can be unsupported for a format (an unknown
// format) while the raw file is still worth keeping and serving back, so a
// document with zero searchable chunks but a stored file is a valid, useful
// result, not an error.
//
// Where what lives: ingest.go creates documents, departments.go files them,
// update.go and patch.go change them, versions.go archives, restores and purges
// their earlier states, attachments.go keeps files alongside them, graph.go
// stores their entities and relations, queue.go embeds and links in the
// background, trash.go and discard.go remove them.
package ingest

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/odinscode-dev/the-knowledge/internal/chunk"
	"github.com/odinscode-dev/the-knowledge/internal/convert"
	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/docvalidity"
	"github.com/odinscode-dev/the-knowledge/internal/embed"
	"github.com/odinscode-dev/the-knowledge/internal/graph"
	"github.com/odinscode-dev/the-knowledge/internal/source"
	"github.com/odinscode-dev/the-knowledge/internal/storage"
)

// previewSuffix distinguishes a converted-for-viewing PDF from the original
// file at the same document id in the same bucket.
const previewSuffix = "-preview.pdf"

// attachmentStoragePrefix namespaces an attachment's object key so it cannot
// collide with its parent document's own storage_path (= the document id) or
// preview (docID + previewSuffix) in the same bucket — an attachment has its
// own generated id, prefixed rather than used bare for the same reason.
const attachmentStoragePrefix = "attachment-"

// MaxAttachmentBytes caps a single attachment's decoded size (deliberately
// generous — a scientific paper or a detailed analysis can easily run 60+
// pages with figures). The MCP layer enforces the
// same limit before it ever reaches here (so a caller gets the answer without
// paying for an upload that will be rejected), this is the defended-in-depth
// backstop for any other caller (e.g. a future REST endpoint).
const MaxAttachmentBytes = 100 << 20 // 100 MiB

// ErrEmpty means the text produced no chunks (empty or whitespace-only).
var ErrEmpty = errors.New("no content to ingest")

// ErrForbidden means RLS rejected the write: the caller tried to restrict a
// document to a group they do not belong to.
var ErrForbidden = errors.New("not allowed to restrict document to a group you are not a member of")

// ErrApproveNowForbidden means a user1/user2 account asked for its document to
// be approved at once: only admin and supervisor may decide that.
var ErrApproveNowForbidden = errors.New("only an admin or supervisor may file a document as approved at once; leave approve_now out and it waits for approval")

// decideApproval says whether a new document starts approved. Admin and
// supervisor choose: approve_now=false is a deliberate draft, otherwise their
// document is approved at once, whatever the global switch says. Everyone else
// follows the switch (on: waits for approval) and may not ask for approve_now=true.
func decideApproval(canSeeAll, approvalRequired bool, approveNow *bool) (bool, error) {
	if approveNow != nil && !*approveNow {
		return false, nil
	}
	if canSeeAll {
		return true, nil
	}
	if approveNow != nil {
		return false, ErrApproveNowForbidden
	}
	return !approvalRequired, nil
}

// approvalStatus is the status word for a document that is approved or not.
func approvalStatus(approved bool) string {
	if approved {
		return "approved"
	}
	return "pending"
}

// ErrNotFound means the document id does not exist, or is not visible to the
// caller (documents_read RLS) — Delete/Update cannot distinguish the two, so
// neither leaks which one it was.
var ErrNotFound = errors.New("document not found")

// ErrNotOwner means the document IS visible to the caller but they may not
// delete/update it (documents_delete/_update RLS: only the creator or an
// admin/supervisor may).
var ErrNotOwner = errors.New("only the document's creator or an admin/supervisor may change it")

// ErrReadOnly means the document mirrors a file in a repository: it is changed
// there, not here. Caller-facing.
var ErrReadOnly = errors.New("this document mirrors a file in a repository and is read-only here: change the file in the repository")

// readOnlyErr turns the database's refusal of a change to a mirrored document into
// ErrReadOnly.
func readOnlyErr(err error) error {
	if err != nil && strings.Contains(err.Error(), "read-only here") {
		return ErrReadOnly
	}
	return err
}

// ErrChunkTooLarge means one chunk exceeded the embedding service's own token
// limit and was rejected outright (never silently truncated —
// KS_CHUNK_SIZE and the service's configured
// limit are supposed to stay comfortably apart, but a chunk of unusually
// token-dense text, e.g. heavy non-Latin script, or a future KS_CHUNK_SIZE
// increase, can still exceed it). Since embedding runs in the index queue
// the write has already been answered by then: the document keeps its
// text and is found by full text, and the blind spot is made impossible to miss
// instead — the document's index_status becomes "failed" with this error and the
// chunk's number as detail, shown by read_knowledge and the REST document.
var ErrChunkTooLarge = errors.New("a chunk is too large for the embedding service to index")

// ErrInvalidChunks means a caller-supplied chunk split
// failed chunk.ValidateChunks — the given chunks do not reconstruct the
// original text exactly when concatenated in order. The underlying error
// (wrapped with %w below at each call site) names the specific problem
// (empty chunk, length mismatch) and is safe to show the calling agent
// directly, same convention as ErrChunkTooLarge.
var ErrInvalidChunks = errors.New("invalid chunks")

// MaxGraphEntities and MaxGraphRelations bound the extraction one document may bring.
const (
	MaxGraphEntities  = 1000
	MaxGraphRelations = 3000
)

// MaxChunks bounds one document. Every chunk is inserted in one transaction and
// embedded by a call to the embedding service, so an unbounded text (a 32 MiB upload
// splits into some 30000 chunks) would occupy the service, a connection and the
// request for hours. The largest document in use has 130.
const MaxChunks = 2000

// ErrTooManyChunks is an ErrInvalidChunks: the split is the caller's to change.
var ErrTooManyChunks = fmt.Errorf("%w: a document may have at most %d chunks (split it into several documents)", ErrInvalidChunks, MaxChunks)

// ErrDepartmentRequired is returned when a new document names no department.
// A document is never filed anywhere by default: visibility is a decision the
// caller makes, and `public` (visible to everyone) only on purpose.
var ErrDepartmentRequired = errors.New("a department is required")

// ErrNoDepartments is returned when the caller sees no department besides the
// reserved public and unassigned ones: until one exists there is nowhere to
// file a document.
var ErrNoDepartments = errors.New("no department to file the document under")

// UnknownDepartmentError names a department reference (id or name) that matched
// no department the caller may see — the message is
// caller-safe (it only echoes the ref the caller sent), so both the REST and
// MCP paths surface it directly.
type UnknownDepartmentError struct{ Ref string }

func (e UnknownDepartmentError) Error() string {
	return fmt.Sprintf("unknown department: %q", e.Ref)
}

// logAudit records one write to the audit trail via
// the SECURITY DEFINER function audit.log_event, inside the caller's own
// operation transaction so the two commit or roll back together. Strict on
// purpose: a failure here fails the operation it records — a compliance log may
// not silently miss an event. The acting user and their display-name snapshot
// are taken from auth.uid() inside the function, never from here.
func logAudit(ctx context.Context, tx pgx.Tx, targetType, targetID, action string, detail map[string]any) error {
	raw := []byte("{}")
	if detail != nil {
		marshaled, err := json.Marshal(detail)
		if err != nil {
			return fmt.Errorf("marshal audit detail: %w", err)
		}
		raw = marshaled
	}
	if _, err := tx.Exec(ctx,
		`select audit.log_event($1, $2::uuid, $3, $4::jsonb)`,
		targetType, targetID, action, raw,
	); err != nil {
		return fmt.Errorf("write audit event: %w", err)
	}
	return nil
}

// Meta is the document metadata a caller supplies. Optional fields are pointers
// so the database defaults apply when they are nil.
type Meta struct {
	Title              string
	Valid              *bool
	ValidFrom          *time.Time
	ValidUntil         *time.Time
	HasPersonReference bool
	CreatedByName      string
	// ApproveNow is the creator's choice for a NEW document: true files it
	// as approved at once, false as waiting for approval. Nil leaves it to the
	// role and the global switch (decideApproval). true is admin/supervisor only
	// (ErrApproveNowForbidden); ignored by Update.
	ApproveNow *bool
	// ContentType is the caller-declared logical content type (e.g.
	// "text/markdown"), independent of any stored file. Nil when the caller
	// did not declare one. Distinct from File.ContentType, which is the
	// uploaded file's actual MIME type.
	ContentType *string
	// Departments is the caller's optional list of department references (id or
	// name) to file the new document under, resolved and assigned in the same
	// transaction as the insert. At least one is required
	// (ErrDepartmentRequired); `public` only when named on purpose. Ignored by
	// Update — a document's departments are managed by the department tools, not
	// by update_knowledge. Names are unique; an unresolvable/invisible reference
	// aborts the whole write with UnknownDepartmentError.
	Departments []string
	// Seed marks a document written by the server's own bootstrap seeding (the
	// Agent Guide, the welcome text): it is filed under `public` on purpose and
	// is exempt from the department requirement, since a fresh instance has no
	// department yet.
	Seed bool
	// SourceSync marks the repository sync's own update of a mirrored document
	// (migration 0062): only it may change one.
	SourceSync bool
	// GraphEntities/GraphRelations are the caller's own GraphRAG extraction —
	// required on the add_knowledge/update_knowledge MCP tools,
	// since there is no server-side extraction
	// call. May be empty (a deliberate "checked, nothing to extract" answer)
	// — see GraphExtractionProvided for how that is told apart from not
	// having supplied an extraction at all.
	GraphEntities  []graph.RawEntity
	GraphRelations []graph.RawRelation
	// GraphExtractionProvided is true when the caller explicitly addressed
	// entities/relations at all — including with empty slices — false when
	// the caller did not supply the concept of an extraction in the first
	// place. This distinction matters because an EMPTY caller-supplied
	// extraction must be trusted as "there is nothing to link" (and stored
	// as such, graph_status "ok"), never silently reinterpreted as "the
	// caller forgot, fall back to automatic extraction" — that reinterpretation
	// is exactly what made GraphRAG data unreliable
	// (the MCP layer therefore REQUIRES the caller to set
	// this, precisely so "forgot" can no longer happen there at all — see
	// internal/mcp's mandatory entities/relations validation).
	GraphExtractionProvided bool
	// Book is the book the document was taken from (migration 0065), already
	// normalized (source.Normalize). On create, nil means none. On update the book is
	// changed only when BookGiven is set: then nil removes it.
	Book      *source.Book
	BookGiven bool
}

func bookArgs(b *source.Book) (title, edition any) {
	if b == nil {
		return nil, nil
	}
	return b.Title, b.Edition
}

// Result reports what was created.
type Result struct {
	DocumentID string `json:"document_id"`
	// Status is where the document stands after this write: "approved" or
	// "pending" (waiting for approval), the same words the list uses.
	Status string `json:"status"`
	Chunks int    `json:"chunks"`
	// IndexStatus is where the document stands in the search index after this
	// write: "indexing" — its chunks are embedded and its graph links written in
	// the background; until then it is found by full text and by id. The
	// document's own index_status says when it is "ready" (or "failed").
	IndexStatus string `json:"index_status"`
	// GraphStatus/GraphStatusDetail report THIS write's GraphRAG enrichment:
	// "queued" while it waits in the index queue, "disabled" without a graph
	// database. The outcome ("ok", "failed", ...) is recorded on the document
	// (graph_status) once the job ran.
	GraphStatus       string `json:"graph_status"`
	GraphStatusDetail string `json:"graph_status_detail,omitempty"`
}

// File is the original uploaded bytes to persist alongside the extracted text,
// when ingest came from a file upload. Nil means there is nothing to store
// (the JSON-body path has no original file, only text).
type File struct {
	ContentType string
	Filename    string
	Data        []byte
}

// Service holds the ingest dependencies.
type Service struct {
	db          *db.DB
	embedder    *embed.Client
	files       *storage.Client
	converter   *convert.Converter
	graphClient *graph.Client
	logger      *slog.Logger
	size        int
	overlap     int
	// maxChunkChars caps a caller-supplied chunk (chunk.ValidateChunks) — see
	// config.Config.MaxChunkChars's doc comment.
	maxChunkChars int
	// wake nudges RunIndexQueue after a write queued a job (queue.go).
	wake chan struct{}
}

// New builds the ingest Service. graphClient may be nil (GraphRAG not
// configured) — Ingest degrades to its pre-GraphRAG behavior unchanged.
func New(database *db.DB, embedder *embed.Client, files *storage.Client, converter *convert.Converter, graphClient *graph.Client, logger *slog.Logger, chunkSize, chunkOverlap, maxChunkChars int) *Service {
	return &Service{
		db: database, embedder: embedder, files: files, converter: converter,
		graphClient: graphClient, logger: logger,
		size: chunkSize, overlap: chunkOverlap, maxChunkChars: maxChunkChars,
		wake: make(chan struct{}, 1),
	}
}

// Ingest chunks text, then writes the document and its chunks under the caller's
// RLS context and queues them for embedding and the graph (queue.go): it answers
// before any call to the embedding service or the graph database. The document's owner (steward) is auth.uid() — the
// authenticated caller — set in SQL, so no user id needs threading through.
// file, when not nil, is stored in Supabase Storage BEFORE the database write
// (so a failed upload never leaves a document row pointing at nothing) and its
// path/content type/filename are recorded on the document.
//
// It returns ErrEmpty only when there is truly nothing to persist — no
// extractable text AND no file. A file with unextractable text (e.g. a PDF
// today, before real extraction exists) still produces a document: zero
// chunks, but a storable, viewable original. It returns ErrForbidden if RLS
// blocks the write.
//
// chunks is the caller's own split — required from
// every MCP-mediated caller (internal/mcp validates its presence before this
// is ever reached), checked here via chunk.ValidateChunks. nil means no agent
// is in the loop at all (documents_reindex.go's legacy-document repair path,
// and the REST/web-upload path) —
// only then does the deterministic algorithm (chunk.Split) still run.
func (s *Service) Ingest(ctx context.Context, claimsJSON string, meta Meta, text string, chunks []string, file *File) (Result, error) {
	if err := (docvalidity.Window{From: meta.ValidFrom, Until: meta.ValidUntil}).Check(); err != nil {
		return Result{}, err
	}
	if chunks != nil {
		if err := chunk.ValidateChunks(text, chunks, s.maxChunkChars); err != nil {
			return Result{}, fmt.Errorf("%w: %s", ErrInvalidChunks, err)
		}
	} else {
		chunks = chunk.Split(text, s.size, s.overlap)
	}
	if len(chunks) == 0 && file == nil {
		return Result{}, ErrEmpty
	}
	if len(chunks) > MaxChunks {
		return Result{}, ErrTooManyChunks
	}

	var createdBy any
	if meta.CreatedByName != "" {
		createdBy = meta.CreatedByName
	}
	var contentType any
	if meta.ContentType != nil {
		contentType = *meta.ContentType
	}

	docID, err := newUUIDv4()
	if err != nil {
		return Result{}, fmt.Errorf("generate document id: %w", err)
	}

	var storagePath, storageContentType, storageFilename, storagePreviewPath any
	if file != nil {
		if err := s.files.Put(ctx, docID, file.ContentType, file.Data); err != nil {
			return Result{}, fmt.Errorf("store file: %w", err)
		}
		storagePath = docID
		storageContentType = file.ContentType
		if file.Filename != "" {
			storageFilename = file.Filename
		}

		// DOCX/XLSX/PPTX render to a PDF preview so the browser can show them
		// at all; a PDF original needs none (already inline-safe). Best-effort:
		// a conversion failure never blocks ingest — the original is already
		// safely stored, and downloads are unaffected either way.
		if convert.Supports(file.ContentType) {
			if pdf, err := s.converter.ToPDF(ctx, file.ContentType, file.Data); err != nil {
				s.logger.Error("preview conversion failed", "document_id", docID, "err", err)
			} else if err := s.files.Put(ctx, docID+previewSuffix, "application/pdf", pdf); err != nil {
				s.logger.Error("preview upload failed", "document_id", docID, "err", err)
			} else {
				storagePreviewPath = docID + previewSuffix
			}
		}
	}

	var previewPath string
	if p, ok := storagePreviewPath.(string); ok {
		previewPath = p
	}

	var approved bool
	bookTitle, bookEdition := bookArgs(meta.Book)
	err = s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var canSeeAll, approvalRequired bool
		if err := tx.QueryRow(ctx, `select knowledge.can_see_all(), knowledge.approval_required()`).Scan(&canSeeAll, &approvalRequired); err != nil {
			return err
		}
		var decideErr error
		approved, decideErr = decideApproval(canSeeAll, approvalRequired, meta.ApproveNow)
		if decideErr != nil {
			return decideErr
		}
		// No RETURNING on purpose: INSERT ... RETURNING re-checks the SELECT
		// policy against the new row, which would reject a caller who files a
		// restricted document into a group they belong to but whose visibility
		// they are not otherwise part of. Writing (with_check: subset of own
		// groups) is decoupled from reading back. We generate the id here.
		//
		// text is stored as-is (migration 0015) so a
		// later Update can archive exactly what this document said before
		// overwriting it, and so a future reindex-all
		// can cover this document even if it came in via the JSON/MCP path with
		// no stored file at all.
		if _, err := tx.Exec(ctx, `
			insert into public.documents
			  (id, title, text, owner_user_id, valid, valid_from, valid_until,
			   has_person_reference, created_by_name, approved_at, approved_by_name, content_type,
			   storage_path, storage_content_type, storage_filename, storage_preview_path,
			   book_title, book_edition)
			values
			  ($1::uuid, $2, $3, auth.uid(), coalesce($4, true), $5, $6,
			   $7, $8,
			   case when $14::bool then now() end,
			   case when $14::bool then $8 end,
			   $9, $10, $11, $12, $13, $15, $16)
		`,
			docID, meta.Title, text, meta.Valid, meta.ValidFrom, meta.ValidUntil,
			meta.HasPersonReference, createdBy, contentType,
			storagePath, storageContentType, storageFilename, storagePreviewPath, approved,
			bookTitle, bookEdition,
		); err != nil {
			return fmt.Errorf("insert document: %w", err)
		}

		// Every document must belong to a department
		// (enforced by the deferred documents_require_department constraint in
		// migration 0020). With no departments given the document goes into the
		// reserved `public` department (unchanged default); when the caller names
		// real departments it is filed under those
		// directly, in this same transaction — no transient public window, and no
		// separate assign call. The document_departments_insert RLS check still
		// gates which departments the caller may use; a resolved-but-unassignable
		// department surfaces as ErrForbidden below, same as any other RLS denial.
		if err := assignDepartments(ctx, tx, docID, meta.Departments, meta.Seed); err != nil {
			return err
		}

		// Without vectors: the index queue embeds them after the answer. The job
		// commits with the chunks, so no document is ever stored without one.
		if err := insertChunks(ctx, tx, docID, chunks); err != nil {
			return err
		}
		if err := enqueueIndex(ctx, tx, docID, meta, false); err != nil {
			return err
		}
		return logAudit(ctx, tx, "document", docID, "create", map[string]any{"title": meta.Title, "approved_immediately": approved})
	})
	if err != nil {
		if file != nil && !errors.Is(err, db.ErrCommitUncertain) {
			s.discardBlobs(docID, previewPath)
		}
		if isRLSDenied(err) {
			return Result{}, ErrForbidden
		}
		return Result{}, err
	}

	s.wakeIndexer()
	return s.writeResult(docID, approved, len(chunks)), nil
}

// writeResult is the answer to a write whose embedding and graph links wait in the
// index queue.
func (s *Service) writeResult(docID string, approved bool, chunks int) Result {
	res := Result{DocumentID: docID, Status: approvalStatus(approved), Chunks: chunks, IndexStatus: IndexIndexing, GraphStatus: graphQueued}
	if s.graphClient == nil {
		res.GraphStatus, res.GraphStatusDetail = "disabled", "GraphRAG not configured (no graph database)"
	}
	return res
}

// isRLSDenied reports whether err is a Postgres insufficient-privilege error,
// which is how a violated RLS WITH CHECK policy surfaces.
func isRLSDenied(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42501"
}

// newUUIDv4 returns a random RFC 4122 version-4 UUID string, without pulling in
// a UUID dependency (crypto/rand is enough).
func newUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant 10
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
