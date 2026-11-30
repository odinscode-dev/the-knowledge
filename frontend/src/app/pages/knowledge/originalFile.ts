// Whether the browser can be trusted to render this content type faithfully
// on its own AND cannot run script in the app origin (PDF, plain text, markdown). Anything else — DOCX/XLSX/PPTX and
// any other binary office format — must never go into an iframe: the browser
// would either prompt a download (fine) or, worse, show the raw bytes as
// garbled text. Mirrors backend/internal/httpapi/files.go's isInlineSafe —
// the backend enforces the same rule on the response's Content-Disposition,
// this is only for deciding whether to OFFER a preview at all.
export function isInlineViewable(contentType: string | null): boolean {
  if (contentType === null) return false;
  const media = contentType.split(";", 1)[0]?.trim().toLowerCase() ?? "";
  return media === "application/pdf" || media === "text/plain" || media === "text/markdown";
}

export function documentFileUrl(documentId: string): string {
  return `/api/v1/documents/${encodeURIComponent(documentId)}/file`;
}

// The rendered PDF preview (DOCX/XLSX/PPTX originals only) — only meaningful
// when the document's hasPreview is true.
export function documentPreviewUrl(documentId: string): string {
  return `/api/v1/documents/${encodeURIComponent(documentId)}/preview`;
}
