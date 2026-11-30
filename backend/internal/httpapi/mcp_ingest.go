package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/docvalidity"
	"github.com/odinscode-dev/the-knowledge/internal/graph"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/internal/mcp"
	"github.com/odinscode-dev/the-knowledge/internal/source"
)

// mcpIngestAdapter bridges the MCP add_knowledge tool to the ingest service:
// it writes the document under the caller's RLS context (filed under the public
// department by default, or under the departments the caller named).
// It implements mcp.Ingester.
//
// Every returned error carries a caller-safe generic message for the
// unclassified case (err != nil but not one of the known sentinels) — the
// real error is never safe to hand to the model (it may leak schema/DB
// detail), but it must not vanish either, so it goes to logger first.
type mcpIngestAdapter struct {
	db     *db.DB
	svc    *ingest.Service
	logger *slog.Logger
}

// AddDocument ingests the text. entities/relations, when the calling agent
// supplied its own extraction, are stored as-is — no server-side model call, no
// ANTHROPIC_API_KEY needed for this path. Every returned error carries a
// caller-safe message so the MCP tool can hand it to the model.
func (a mcpIngestAdapter) AddDocument(
	ctx context.Context,
	claimsJSON, title, text, contentType string,
	chunks []string,
	departments []string,
	entities []mcp.GraphEntityArg,
	relations []mcp.GraphRelationArg,
	window docvalidity.Window,
	approveNow *bool,
	book *source.Book,
) (string, int, string, mcp.WriteOutcome, error) {
	var ct *string
	if contentType != "" {
		ct = &contentType
	}
	meta := ingest.Meta{
		Title: title, ContentType: ct,
		Departments:    departments,
		ValidFrom:      window.From,
		ValidUntil:     window.Until,
		GraphEntities:  toRawEntities(entities),
		GraphRelations: toRawRelations(relations),
		// Always true here: mcp.Server validates that the caller addressed
		// entities/relations (even with empty slices) before ever calling
		// AddDocument at all — see internal/mcp's callIngest.
		// By the time execution reaches this
		// adapter, "the caller forgot" is no longer a possible state.
		GraphExtractionProvided: true,
		ApproveNow:              approveNow,
		Book:                    book,
	}

	res, err := a.svc.Ingest(ctx, claimsJSON, meta, text, chunks, nil)
	var unknownDept ingest.UnknownDepartmentError
	switch {
	case errors.As(err, &unknownDept):
		// Caller-safe: names only the reference the caller sent.
		return "", 0, "", mcp.WriteOutcome{}, unknownDept
	case errors.Is(err, ingest.ErrDepartmentRequired):
		return "", 0, "", mcp.WriteOutcome{}, errors.New("a department is required: pass departments (see list_departments) and ask the user where the document belongs; `public` only if they want it visible to everyone")
	case errors.Is(err, ingest.ErrNoDepartments):
		return "", 0, "", mcp.WriteOutcome{}, errors.New("there is no department yet, only the reserved public and unassigned ones: propose a structure to the user and create one (create_department) before adding documents")
	case errors.Is(err, ingest.ErrApproveNowForbidden):
		return "", 0, "", mcp.WriteOutcome{}, err
	case errors.Is(err, ingest.ErrForbidden):
		return "", 0, "", mcp.WriteOutcome{}, errors.New("not allowed to create this document, or to file it under one of the given departments")
	case errors.Is(err, docvalidity.ErrRange):
		return "", 0, "", mcp.WriteOutcome{}, err
	case errors.Is(err, ingest.ErrEmpty):
		return "", 0, "", mcp.WriteOutcome{}, errors.New("no content to store")
	case errors.Is(err, ingest.ErrChunkTooLarge):
		// Precise and caller-safe (names a chunk number/length, not schema/DB
		// detail): it
		// must reach whoever submitted the text, not just the server log.
		return "", 0, "", mcp.WriteOutcome{}, err
	case errors.Is(err, ingest.ErrInvalidChunks):
		// Precise and caller-safe (names the exact mismatch), same reasoning as
		// ErrChunkTooLarge.
		return "", 0, "", mcp.WriteOutcome{}, err
	case err != nil:
		a.logger.Error("add_knowledge failed", "err", err)
		return "", 0, "", mcp.WriteOutcome{}, errors.New("internal error while storing the document")
	}
	return res.DocumentID, res.Chunks, res.Status, writeOutcome(res), nil
}

// writeOutcome is the index and graph status of a write as the MCP tools report it.
func writeOutcome(res ingest.Result) mcp.WriteOutcome {
	return mcp.WriteOutcome{
		IndexStatus: res.IndexStatus,
		Graph:       mcp.GraphEnrichmentStatus{Status: res.GraphStatus, Detail: res.GraphStatusDetail},
	}
}

// UpdateDocument replaces the document's title/text/content_type and, if given,
// its graph edges. It never touches the document's departments (update_knowledge
// does not change visibility — see mcp.Updater). Implements mcp.Updater.
func (a mcpIngestAdapter) UpdateDocument(
	ctx context.Context,
	claimsJSON, docID, title, text, contentType string,
	chunks []string,
	entities []mcp.GraphEntityArg,
	relations []mcp.GraphRelationArg,
	book *source.Book,
) (int, string, mcp.WriteOutcome, error) {
	var ct *string
	if contentType != "" {
		ct = &contentType
	}
	meta := ingest.Meta{
		Title: title, ContentType: ct,
		GraphEntities:  toRawEntities(entities),
		GraphRelations: toRawRelations(relations),
		// See AddDocument's identical comment — always true here.
		GraphExtractionProvided: true,
	}
	// nil leaves the book as it is; an empty one removes it (update_knowledge's book).
	if book != nil {
		meta.BookGiven = true
		if book.Title != "" {
			meta.Book = book
		}
	}

	res, err := a.svc.Update(ctx, claimsJSON, docID, meta, text, chunks)
	switch {
	case errors.Is(err, ingest.ErrEmpty):
		return 0, "", mcp.WriteOutcome{}, errors.New("no content to store")
	case errors.Is(err, ingest.ErrNotFound):
		return 0, "", mcp.WriteOutcome{}, errors.New("no such document, or you cannot see it")
	case errors.Is(err, ingest.ErrReadOnly):
		return 0, "", mcp.WriteOutcome{}, err
	case errors.Is(err, ingest.ErrNotOwner):
		return 0, "", mcp.WriteOutcome{}, errors.New("only the document's creator or an admin/supervisor may update it")
	case errors.Is(err, ingest.ErrChunkTooLarge):
		return 0, "", mcp.WriteOutcome{}, err
	case errors.Is(err, ingest.ErrInvalidChunks):
		return 0, "", mcp.WriteOutcome{}, err
	case err != nil:
		a.logger.Error("update_knowledge failed", "document_id", docID, "err", err)
		return 0, "", mcp.WriteOutcome{}, errors.New("internal error while updating the document")
	}
	return res.Chunks, res.Status, writeOutcome(res), nil
}

// DeleteDocument implements mcp.Deleter.
func (a mcpIngestAdapter) DeleteDocument(ctx context.Context, claimsJSON, docID string) error {
	err := a.svc.Trash(ctx, claimsJSON, docID)
	switch {
	case errors.Is(err, ingest.ErrNotFound):
		return errors.New("no such document, or you cannot see it")
	case errors.Is(err, ingest.ErrReadOnly):
		return err
	case errors.Is(err, ingest.ErrNotOwner):
		return errors.New("only the document's creator or an admin/supervisor may delete it")
	case err != nil:
		a.logger.Error("delete_knowledge failed", "document_id", docID, "err", err)
		return errors.New("internal error while deleting the document")
	}
	return nil
}

// UploadAttachment implements mcp.AttachmentManager. Mirrors AddDocument's
// existing behavior of not threading a creator name through the MCP surface
// (see ingest.Meta.CreatedByName above — the REST path populates it from the
// authenticated human's profile; the MCP path never has, consistently).
func (a mcpIngestAdapter) UploadAttachment(ctx context.Context, claimsJSON, docID, filename, contentType string, data []byte) (mcp.AttachmentInfo, error) {
	att, err := a.svc.UploadAttachment(ctx, claimsJSON, docID, "", ingest.File{
		ContentType: contentType, Filename: filename, Data: data,
	})
	switch {
	case errors.Is(err, ingest.ErrEmpty):
		return mcp.AttachmentInfo{}, errors.New("no content to store")
	case errors.Is(err, ingest.ErrTooLarge):
		return mcp.AttachmentInfo{}, err
	case errors.Is(err, ingest.ErrNotFound):
		return mcp.AttachmentInfo{}, errors.New("no such document, or you cannot see it")
	case errors.Is(err, ingest.ErrNotOwner):
		return mcp.AttachmentInfo{}, errors.New("only the document's creator or an admin/supervisor may attach files to it")
	case err != nil:
		a.logger.Error("upload_attachment failed", "document_id", docID, "err", err)
		return mcp.AttachmentInfo{}, errors.New("internal error while storing the attachment")
	}
	return toMCPAttachment(att), nil
}

// ListAttachments implements mcp.AttachmentManager.
func (a mcpIngestAdapter) ListAttachments(ctx context.Context, claimsJSON, docID string) ([]mcp.AttachmentInfo, error) {
	list, err := a.svc.ListAttachments(ctx, claimsJSON, docID)
	switch {
	case errors.Is(err, ingest.ErrNotFound):
		return nil, errors.New("no such document, or you cannot see it")
	case err != nil:
		a.logger.Error("list_attachments failed", "document_id", docID, "err", err)
		return nil, errors.New("internal error while listing attachments")
	}
	out := make([]mcp.AttachmentInfo, len(list))
	for i, att := range list {
		out[i] = toMCPAttachment(att)
	}
	return out, nil
}

// DeleteAttachment implements mcp.AttachmentManager.
func (a mcpIngestAdapter) DeleteAttachment(ctx context.Context, claimsJSON, attachmentID string) error {
	err := a.svc.DeleteAttachment(ctx, claimsJSON, attachmentID)
	switch {
	case errors.Is(err, ingest.ErrNotFound):
		return errors.New("no such attachment, or you cannot see it")
	case errors.Is(err, ingest.ErrNotOwner):
		return errors.New("only the parent document's creator or an admin/supervisor may delete it")
	case err != nil:
		a.logger.Error("delete_attachment failed", "attachment_id", attachmentID, "err", err)
		return errors.New("internal error while deleting the attachment")
	}
	return nil
}

// toMCPAttachment converts internal/ingest's Attachment to the MCP-facing
// shape — identical fields, kept separate so internal/mcp does not need to
// import internal/ingest (same decoupling as toRawEntities/toRawRelations
// below).
func toMCPAttachment(a ingest.Attachment) mcp.AttachmentInfo {
	return mcp.AttachmentInfo{
		ID: a.ID, DocumentID: a.DocumentID, Filename: a.Filename, ContentType: a.ContentType,
		SizeBytes: a.SizeBytes, CreatedByName: a.CreatedByName,
		CreatedAt: a.CreatedAt.Format(time.RFC3339),
	}
}

// toRawEntities/toRawRelations convert the MCP tool's argument shape to
// internal/graph's — identical fields, kept as separate types so internal/mcp
// does not need to import internal/graph (same decoupling as Ingester's other
// primitive-typed parameters).
// PatchDocument applies a patch_knowledge call. nil entities/relations keep
// the document's graph links; both given replace them, like update_knowledge.
func (a mcpIngestAdapter) PatchDocument(
	ctx context.Context,
	claimsJSON, docID, title, contentType string,
	edits []mcp.ChunkEdit,
	entities *[]mcp.GraphEntityArg,
	relations *[]mcp.GraphRelationArg,
) (int, string, mcp.WriteOutcome, error) {
	meta := ingest.Meta{Title: title}
	if contentType != "" {
		meta.ContentType = &contentType
	}
	if entities != nil && relations != nil {
		meta.GraphEntities = toRawEntities(*entities)
		meta.GraphRelations = toRawRelations(*relations)
		meta.GraphExtractionProvided = true
	}
	converted := make([]ingest.ChunkEdit, len(edits))
	for i, e := range edits {
		converted[i] = ingest.ChunkEdit{Op: e.Op, Chunk: e.Chunk, Chunks: e.Chunks}
	}

	res, err := a.svc.Patch(ctx, claimsJSON, docID, meta, converted)
	switch {
	case errors.Is(err, ingest.ErrNotFound):
		return 0, "", mcp.WriteOutcome{}, errors.New("no such document, or you cannot see it")
	case errors.Is(err, ingest.ErrNotOwner):
		return 0, "", mcp.WriteOutcome{}, errors.New("only the document's creator or an admin/supervisor may change it")
	case errors.Is(err, ingest.ErrInvalidEdit), errors.Is(err, ingest.ErrNotPatchable), errors.Is(err, ingest.ErrInvalidChunks), errors.Is(err, ingest.ErrReadOnly):
		return 0, "", mcp.WriteOutcome{}, err
	case err != nil:
		a.logger.Error("patch_knowledge failed", "document_id", docID, "err", err)
		return 0, "", mcp.WriteOutcome{}, errors.New("internal error while patching the document")
	}
	return res.Chunks, res.Status, writeOutcome(res), nil
}

func toRawEntities(in []mcp.GraphEntityArg) []graph.RawEntity {
	if len(in) == 0 {
		return nil
	}
	out := make([]graph.RawEntity, len(in))
	for i, e := range in {
		out[i] = graph.RawEntity{ID: e.ID, Name: e.Name, Type: e.Type}
	}
	return out
}

func toRawRelations(in []mcp.GraphRelationArg) []graph.RawRelation {
	if len(in) == 0 {
		return nil
	}
	out := make([]graph.RawRelation, len(in))
	for i, r := range in {
		out[i] = graph.RawRelation{From: r.From, To: r.To, Type: r.Type}
	}
	return out
}

// PurgeVersions implements mcp.Deleter.
func (a mcpIngestAdapter) PurgeVersions(ctx context.Context, claimsJSON, docID string, from, to *int) (int, error) {
	removed, err := a.svc.PurgeVersions(ctx, claimsJSON, docID, from, to)
	switch {
	case errors.Is(err, ingest.ErrNotFound):
		return 0, errors.New("no such document, or you cannot see it")
	case errors.Is(err, ingest.ErrPurgeForbidden):
		return 0, err
	case err != nil:
		a.logger.Error("purge_document_versions failed", "document_id", docID, "err", err)
		return 0, errors.New("internal error while purging versions")
	}
	return removed, nil
}

// SetValidity implements mcp.Updater: invalidate or reinstate a document and
// move its dates.
func (a mcpIngestAdapter) SetValidity(ctx context.Context, claimsJSON, docID string, change docvalidity.Change) (docvalidity.Result, error) {
	res, err := a.svc.SetValidity(ctx, claimsJSON, docID, change)
	switch {
	case errors.Is(err, ingest.ErrNotFound):
		return docvalidity.Result{}, errors.New("no such document, or you cannot see it")
	case errors.Is(err, ingest.ErrNotOwner):
		return docvalidity.Result{}, errors.New("only the document's creator or an admin/supervisor may change its validity")
	case errors.Is(err, docvalidity.ErrEmptyChange), errors.Is(err, docvalidity.ErrRange), errors.Is(err, docvalidity.ErrReasonTooLong):
		// Precise and caller-safe: names what to fix.
		return docvalidity.Result{}, err
	case err != nil:
		a.logger.Error("set_knowledge_validity failed", "document_id", docID, "err", err)
		return docvalidity.Result{}, errors.New("internal error while changing the validity")
	}
	return res, nil
}

// ApproveDocument and RejectDocument implement mcp.Updater's approval tools with
// the same code the REST endpoints run (approveDocument, rejectDocument).
func (a mcpIngestAdapter) ApproveDocument(ctx context.Context, claimsJSON, docID string) (string, error) {
	title, err := approveDocument(ctx, a.db, claimsJSON, docID)
	return title, a.approvalError("approve_knowledge", docID, err)
}

func (a mcpIngestAdapter) RejectDocument(ctx context.Context, claimsJSON, docID, reason string) (string, error) {
	title, err := rejectDocument(ctx, a.db, claimsJSON, docID, reason)
	return title, a.approvalError("reject_knowledge", docID, err)
}

// approvalError passes on the outcomes that are the model's to act on and turns
// anything else into a generic message, the detail going to the log.
func (a mcpIngestAdapter) approvalError(tool, docID string, err error) error {
	switch {
	case err == nil,
		errors.Is(err, errApprovalDenied), errors.Is(err, errNotPendingDoc), errors.Is(err, errNotRejectableDoc),
		errors.Is(err, errReasonBlank), errors.Is(err, errReasonOverlong):
		return err
	}
	a.logger.Error(tool+" failed", "document_id", docID, "err", err)
	return errors.New("internal error while deciding on the document")
}

// versionError turns the ingest errors of the version tools into messages the
// model can act on.
func (a mcpIngestAdapter) versionError(tool, docID string, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ingest.ErrNotFound):
		return errors.New("no such document, or you cannot see it")
	case errors.Is(err, ingest.ErrVersionNotFound):
		return errors.New("no such version of this document (list_knowledge_versions shows which exist)")
	case errors.Is(err, ingest.ErrNotOwner):
		return errors.New("only the document's creator or an admin/supervisor may restore a version")
	case errors.Is(err, ingest.ErrEmpty):
		return errors.New("this version has no recoverable text, so it cannot be restored")
	case errors.Is(err, ingest.ErrChunkTooLarge):
		return err
	case errors.Is(err, ingest.ErrInvalidChunks):
		return err
	}
	a.logger.Error(tool+" failed", "document_id", docID, "err", err)
	return errors.New("internal error while handling the versions")
}

// ListVersions, ReadVersion and RestoreVersion implement mcp.Updater's version
// tools on the same service the REST endpoints use.
func (a mcpIngestAdapter) ListVersions(ctx context.Context, claimsJSON, docID string) ([]mcp.VersionInfo, error) {
	versions, err := a.svc.ListVersions(ctx, claimsJSON, docID)
	if err != nil {
		return nil, a.versionError("list_knowledge_versions", docID, err)
	}
	out := make([]mcp.VersionInfo, 0, len(versions))
	for _, v := range versions {
		out = append(out, versionInfoOf(v))
	}
	return out, nil
}

func versionInfoOf(v ingest.Version) mcp.VersionInfo {
	return mcp.VersionInfo{
		VersionNumber: v.VersionNumber, Title: v.Title, ChangedByName: v.ChangedByName,
		SupersededAt: v.SupersededAt, ChunkCount: v.ChunkCount, TextIsApproximate: v.TextIsApproximate,
	}
}

func (a mcpIngestAdapter) ReadVersion(ctx context.Context, claimsJSON, docID string, versionNumber int) (mcp.VersionContent, error) {
	v, err := a.svc.GetVersion(ctx, claimsJSON, docID, versionNumber)
	if err != nil {
		return mcp.VersionContent{}, a.versionError("read_knowledge_version", docID, err)
	}
	return mcp.VersionContent{VersionInfo: versionInfoOf(v), ContentType: v.ContentType, Text: v.Text}, nil
}

func (a mcpIngestAdapter) RestoreVersion(ctx context.Context, claimsJSON, docID string, versionNumber int) (int, string, error) {
	res, err := a.svc.RestoreVersion(ctx, claimsJSON, docID, versionNumber)
	if err != nil {
		return 0, "", a.versionError("restore_knowledge_version", docID, err)
	}
	return res.Chunks, res.Status, nil
}

// ListTrash implements mcp.Deleter.
func (a mcpIngestAdapter) ListTrash(ctx context.Context, claimsJSON string) ([]mcp.TrashedDocument, error) {
	list, err := a.svc.ListTrash(ctx, claimsJSON)
	if err != nil {
		return nil, err
	}
	out := make([]mcp.TrashedDocument, 0, len(list))
	for _, d := range list {
		by := ""
		if d.DeletedByName != nil {
			by = *d.DeletedByName
		}
		out = append(out, mcp.TrashedDocument{ID: d.ID, Title: d.Title, DeletedAt: d.DeletedAt, DeletedByName: by, PurgeAfter: d.PurgeAfter})
	}
	return out, nil
}

// RestoreDocument implements mcp.Deleter.
func (a mcpIngestAdapter) RestoreDocument(ctx context.Context, claimsJSON, docID string) error {
	err := a.svc.Restore(ctx, claimsJSON, docID)
	switch {
	case errors.Is(err, ingest.ErrNotInTrash):
		return errors.New("no such document in the trash (see list_trash)")
	case err != nil:
		a.logger.Error("restore_knowledge failed", "document_id", docID, "err", err)
		return errors.New("internal error while restoring the document")
	}
	return nil
}

// PurgeDocument implements mcp.Deleter.
func (a mcpIngestAdapter) PurgeDocument(ctx context.Context, claimsJSON, docID string) error {
	err := a.svc.PurgeTrashed(ctx, claimsJSON, docID)
	switch {
	case errors.Is(err, ingest.ErrNotAdmin):
		return errors.New("only an admin or supervisor may remove a document from the trash for good")
	case errors.Is(err, ingest.ErrNotInTrash):
		return errors.New("no such document in the trash (see list_trash)")
	case err != nil:
		a.logger.Error("purge_knowledge failed", "document_id", docID, "err", err)
		return errors.New("internal error while removing the document")
	}
	return nil
}
