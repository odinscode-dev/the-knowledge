import type { SearchResult } from "./schemas";

export type { Group, SearchResult } from "./schemas";

// Search returns per-chunk hits; the UI groups them by document so the middle
// column reads as a list of documents (not chunks) and the viewer can show
// every matched passage of the picked document at once.
export interface KnowledgeDoc {
  documentId: string;
  title: string;
  approved: boolean;
  rejected: boolean;
  rejectedReason: string | null;
  valid: boolean;
  expired: boolean;
  createdByName: string | null;
  approvedByName: string | null;
  storagePath: string | null;
  storageContentType: string | null;
  contentType: string | null;
  hasPreview: boolean;
  graphStatus: "disabled" | "ok" | "failed";
  graphStatusDetail: string | null;
  // Best chunk score across this document's matched passages, for ordering.
  score: number;
  // Matched passages of this document, best score first.
  passages: SearchResult[];
}

// Groups per-chunk results into documents, each carrying its matched passages
// (best first) and keeping the backend's overall best-first document order.
export function groupByDocument(results: readonly SearchResult[]): KnowledgeDoc[] {
  const byId = new Map<string, KnowledgeDoc>();
  const order: string[] = [];
  for (const r of results) {
    let doc = byId.get(r.document_id);
    if (doc === undefined) {
      doc = {
        documentId: r.document_id,
        title: r.title,
        approved: r.approved,
        rejected: r.rejected === true,
        rejectedReason: r.rejected_reason ?? null,
        valid: r.valid,
        expired: r.expired,
        createdByName: r.created_by_name ?? null,
        approvedByName: r.approved_by_name ?? null,
        storagePath: r.storage_path ?? null,
        storageContentType: r.storage_content_type ?? null,
        contentType: r.content_type ?? null,
        hasPreview: r.storage_preview_path != null,
        graphStatus: r.graph_status,
        graphStatusDetail: r.graph_status_detail ?? null,
        score: r.score,
        passages: [],
      };
      byId.set(r.document_id, doc);
      order.push(r.document_id);
    }
    doc.passages.push(r);
    if (r.score > doc.score) doc.score = r.score;
  }
  for (const doc of byId.values()) {
    doc.passages.sort((a, b) => b.score - a.score);
  }
  // Results already arrive best-first, so first-seen order is document order.
  return order.map((id) => {
    const doc = byId.get(id);
    if (doc === undefined) throw new Error("groupByDocument: lost a document id");
    return doc;
  });
}
