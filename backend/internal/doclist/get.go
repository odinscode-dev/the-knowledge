package doclist

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
	"github.com/odinscode-dev/the-knowledge/internal/source"
)

// ErrNotFound means the document does not exist or the caller may not see it —
// deliberately indistinguishable, like everywhere else.
var ErrNotFound = errors.New("document not found")

// Chunk is one stored passage of a document.
type Chunk struct {
	Index   int    `json:"chunk_index"`
	Content string `json:"content"`
	// PageFrom/PageTo are the printed pages the chunk covers, from the page markers
	// in the text (internal/source); 0 when the text has none.
	PageFrom int `json:"page_from,omitempty"`
	PageTo   int `json:"page_to,omitempty"`
}

// Detail is one whole document: its row, its stored text and every chunk, plus
// the record fields a reader of the whole document is shown (who wrote and who
// approved it, the original file, the graph outcome) under the same JSON names
// as a search result, so a client reads both the same way.
type Detail struct {
	Document
	ContentType string `json:"content_type,omitempty"`
	// Book is the book the document was taken from, nil for none.
	Book *source.Book `json:"book,omitempty"`
	// ValidFrom is when the document comes into force, nil for at once; its
	// end, ValidUntil, is part of Document.
	ValidFrom      *time.Time `json:"valid_from,omitempty"`
	CreatedByName  *string    `json:"created_by_name,omitempty"`
	ApprovedByName *string    `json:"approved_by_name,omitempty"`
	// StoragePath, StorageContentType and StoragePreviewPath describe the
	// original file, when one is stored; a client only checks the presence of
	// the preview path (the preview is fetched by document id).
	StoragePath        *string `json:"storage_path,omitempty"`
	StorageContentType *string `json:"storage_content_type,omitempty"`
	StoragePreviewPath *string `json:"storage_preview_path,omitempty"`
	// GraphStatus is the outcome of the last GraphRAG enrichment: "disabled",
	// "ok" or "failed" (GraphStatusDetail says why).
	GraphStatus       string  `json:"graph_status"`
	GraphStatusDetail *string `json:"graph_status_detail,omitempty"`
	// IndexStatus is where the document stands in the search index:
	// "indexing" while its chunks wait for their vectors in the index queue (found
	// by full text and by id meanwhile), "ready", or "failed" (IndexStatusDetail
	// says why; while indexing it carries the last error of a retry).
	IndexStatus       string  `json:"index_status"`
	IndexStatusDetail *string `json:"index_status_detail,omitempty"`
	// VersionCounter is the highest version number ever archived (migration
	// 0032); the live document is the next one. Purged numbers are never reused,
	// so the newest remaining version can be lower.
	VersionCounter int `json:"version_counter"`
	// Permissions are what the caller may do with this document, decided by the
	// same database functions the row-level security uses, so a client offers
	// exactly the actions the server will accept.
	Permissions Permissions `json:"permissions"`
	// Text is the text as it was submitted, or nil for a document stored before
	// migration 0015 and never updated since — for those the chunks are all
	// there is (and, depending on how they were split, may overlap).
	Text *string `json:"text"`
	// Chunks are complete and in order.
	Chunks []Chunk `json:"chunks"`
}

// Permissions says which actions on one document the caller may take. Edit
// covers every change to the document itself — text, departments,
// attachments, restoring a version, deleting it — and is its creator or an
// admin/supervisor (knowledge.can_write_document). Approving and purging
// archived versions are admin/supervisor only (knowledge.can_see_all).
type Permissions struct {
	Edit    bool `json:"edit"`
	Approve bool `json:"approve"`
	// Reject is who may reject a document awaiting approval: the same
	// people as Approve.
	Reject        bool `json:"reject"`
	PurgeVersions bool `json:"purge_versions"`
}

// scanDocument reads one row of rowColumns; extra receives any columns the
// caller appended after them.
func scanDocument(row pgx.Row, extra ...any) (Document, error) {
	var d Document
	var departments []byte
	dest := append([]any{&d.DocumentID, &d.Title, &d.Approved, &d.Valid, &d.Expired,
		&d.CreatedAt, &d.UpdatedAt, &departments, &d.ChunkCount,
		&d.ValidUntil, &d.InvalidatedAt, &d.InvalidatedByName, &d.InvalidatedReason,
		&d.RejectedAt, &d.RejectedByName, &d.RejectedReason}, extra...)
	if err := row.Scan(dest...); err != nil {
		return Document{}, err
	}
	d.Rejected = d.RejectedAt != nil
	d.Status = string(docfilter.StatusOf(d.Approved, d.Rejected))
	if err := json.Unmarshal(departments, &d.Departments); err != nil {
		return Document{}, err
	}
	return d, nil
}

// uuidRE is the canonical text form of a document id.
var uuidRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Get returns one document with its text and all chunks, under the caller's
// row-level security. A malformed id is simply not
// found. The id is compared as a uuid, so the primary key finds the row; the
// earlier `d.id::text = $1` read every document to compare text.
func Get(ctx context.Context, database *db.DB, claimsJSON, id string) (Detail, error) {
	if !uuidRE.MatchString(id) {
		return Detail{}, ErrNotFound
	}
	detail := Detail{Chunks: []Chunk{}}
	err := database.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var contentType *string
		var seesAll bool
		var bookTitle, bookEdition *string
		d, err := scanDocument(tx.QueryRow(ctx,
			`select `+rowColumns+`, d.content_type, d.text,
			        d.valid_from, d.created_by_name, d.approved_by_name, d.storage_path,
			        d.storage_content_type, d.storage_preview_path, d.graph_status, d.graph_status_detail,
			        d.index_status, d.index_status_detail, d.version_counter,
			        knowledge.can_write_document(d.id), knowledge.can_see_all(),
			        d.book_title, d.book_edition
			 from public.documents d where d.id = $1::uuid`, id),
			&contentType, &detail.Text,
			&detail.ValidFrom, &detail.CreatedByName, &detail.ApprovedByName, &detail.StoragePath,
			&detail.StorageContentType, &detail.StoragePreviewPath, &detail.GraphStatus, &detail.GraphStatusDetail,
			&detail.IndexStatus, &detail.IndexStatusDetail, &detail.VersionCounter,
			&detail.Permissions.Edit, &seesAll,
			&bookTitle, &bookEdition)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		detail.Document = d
		detail.Permissions.Approve = seesAll
		detail.Permissions.Reject = seesAll
		detail.Permissions.PurgeVersions = seesAll
		if contentType != nil {
			detail.ContentType = *contentType
		}
		if bookTitle != nil && bookEdition != nil {
			detail.Book = &source.Book{Title: *bookTitle, Edition: *bookEdition}
		}

		rows, err := tx.Query(ctx, `select chunk_index, content from public.document_chunks
			where document_id = $1::uuid order by chunk_index`, d.DocumentID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c Chunk
			if err := rows.Scan(&c.Index, &c.Content); err != nil {
				return err
			}
			detail.Chunks = append(detail.Chunks, c)
		}
		return rows.Err()
	})
	if err != nil {
		return Detail{}, err
	}
	texts := make([]string, len(detail.Chunks))
	for i, c := range detail.Chunks {
		texts[i] = c.Content
	}
	for i, p := range source.AllPages(texts) {
		detail.Chunks[i].PageFrom, detail.Chunks[i].PageTo = p[0], p[1]
	}
	return detail, nil
}
