// What a validity change (audit action set_validity) did, in words:
// "Valid until: 10.10.2026 → 31.03.2027 · Reason: …". The row keeps the state
// before and after; only what differs is shown.

export interface ValidityDetailWords {
  valid: string;
  validFrom: string;
  validUntil: string;
  reason: string;
  yes: string;
  no: string;
  none: string;
  // A date as the reader is used to seeing one.
  date: (iso: string) => string;
}

interface ValidityState {
  valid: boolean | null;
  validFrom: string | null;
  validUntil: string | null;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function stateOf(value: unknown): ValidityState | null {
  if (!isRecord(value)) return null;
  const text = (v: unknown) => (typeof v === "string" ? v : null);
  return {
    valid: typeof value["valid"] === "boolean" ? value["valid"] : null,
    validFrom: text(value["valid_from"]),
    validUntil: text(value["valid_until"]),
  };
}

// null when the row carries no before/after (it is not a validity change).
export function validityDetailText(
  detail: Record<string, unknown>,
  words: ValidityDetailWords,
): string | null {
  const before = stateOf(detail["before"]);
  const after = stateOf(detail["after"]);
  if (before === null || after === null) return null;

  const flag = (v: boolean | null) => (v === null ? words.none : v ? words.yes : words.no);
  const day = (v: string | null) => (v === null ? words.none : words.date(v));
  const parts: string[] = [];
  if (before.valid !== after.valid) {
    parts.push(`${words.valid}: ${flag(before.valid)} → ${flag(after.valid)}`);
  }
  if (before.validFrom !== after.validFrom) {
    parts.push(`${words.validFrom}: ${day(before.validFrom)} → ${day(after.validFrom)}`);
  }
  if (before.validUntil !== after.validUntil) {
    parts.push(`${words.validUntil}: ${day(before.validUntil)} → ${day(after.validUntil)}`);
  }
  if (typeof detail["reason"] === "string" && detail["reason"] !== "") {
    parts.push(`${words.reason}: ${detail["reason"]}`);
  }
  return parts.join(" · ");
}
