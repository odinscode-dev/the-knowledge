import type { DocumentListRow } from "./api";

// Why a document no longer applies and since when. A document can be
// both invalid (marked so by hand) and expired; the hand decision is the
// stronger statement and the one shown.
export interface Lapse {
  kind: "invalid" | "expired";
  // The moment it stopped applying: when it was marked invalid, or its
  // valid_until. null for a document marked invalid before that was recorded.
  since: string | null;
  // Who marked it invalid, and the reason given; only for kind "invalid".
  by: string | null;
  reason: string | null;
}

// null for a document that applies.
export function lapseOf(
  row: Pick<
    DocumentListRow,
    | "valid"
    | "expired"
    | "valid_until"
    | "invalidated_at"
    | "invalidated_by_name"
    | "invalidated_reason"
  >,
): Lapse | null {
  if (!row.valid) {
    return {
      kind: "invalid",
      since: row.invalidated_at ?? null,
      by: nonEmpty(row.invalidated_by_name),
      reason: nonEmpty(row.invalidated_reason),
    };
  }
  if (row.expired) {
    return { kind: "expired", since: row.valid_until ?? null, by: null, reason: null };
  }
  return null;
}

function nonEmpty(value: string | null | undefined): string | null {
  return value == null || value === "" ? null : value;
}
