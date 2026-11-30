import type { DocumentDetail } from "../knowledge/api";
import type { DocumentUpdate } from "./api";

export interface DraftPassage {
  // Only for React's list keys; never sent.
  key: number;
  content: string;
}

// A document being edited. Passage by passage when its passages add up to its
// text exactly — then the boundaries someone chose by hand survive the edit.
// As one text otherwise (an uploaded file, split by the algorithm with
// overlaps): the server splits it anew on save, as it did the first time.
export type EditDraft =
  | { mode: "passages"; title: string; passages: DraftPassage[] }
  | { mode: "text"; title: string; text: string };

let nextKey = 0;
export function newPassage(content: string): DraftPassage {
  nextKey += 1;
  return { key: nextKey, content };
}

// The draft a document starts editing from. The server's own rule for
// passages is that, concatenated in order, they equal the trimmed text; a
// document without a stored text (from before texts were kept) has only its
// passages, which then become the text.
export function draftFrom(detail: DocumentDetail): EditDraft {
  const contents = detail.chunks.map((c) => c.content);
  if (detail.text === null || contents.join("") === detail.text.trim()) {
    return { mode: "passages", title: detail.title, passages: contents.map(newPassage) };
  }
  return { mode: "text", title: detail.title, text: detail.text };
}

export type DraftProblem =
  | { kind: "emptyTitle" }
  | { kind: "emptyPassage"; number: number }
  | { kind: "emptyText" };

// What would be sent for a draft, or why it cannot be sent yet.
export function updateFrom(
  draft: EditDraft,
  contentType: string,
): { update: DocumentUpdate } | { problem: DraftProblem } {
  const title = draft.title.trim();
  if (title === "") return { problem: { kind: "emptyTitle" } };
  if (draft.mode === "text") {
    if (draft.text.trim() === "") return { problem: { kind: "emptyText" } };
    return { update: { title, text: draft.text, content_type: contentType, chunks: null } };
  }
  const empty = draft.passages.findIndex((p) => p.content.trim() === "");
  if (empty >= 0) return { problem: { kind: "emptyPassage", number: empty + 1 } };
  // The text is the passages one after another; its ends are trimmed, as the
  // server compares against the trimmed text.
  const chunks = draft.passages.map((p) => p.content);
  const last = chunks.length - 1;
  chunks[0] = (chunks[0] ?? "").trimStart();
  chunks[last] = (chunks[last] ?? "").trimEnd();
  return { update: { title, text: chunks.join(""), content_type: contentType, chunks } };
}
