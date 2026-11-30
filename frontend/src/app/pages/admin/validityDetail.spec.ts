import { describe, expect, it } from "vitest";
import { type ValidityDetailWords, validityDetailText } from "./validityDetail";

const words: ValidityDetailWords = {
  valid: "Valid",
  validFrom: "From",
  validUntil: "Until",
  reason: "Reason",
  yes: "yes",
  no: "no",
  none: "none",
  date: (iso) => iso.slice(0, 10),
};

const state = (valid: boolean, from: string | null, until: string | null) => ({
  valid,
  valid_from: from,
  valid_until: until,
});

describe("validityDetailText", () => {
  it("shows only what changed, and the reason", () => {
    const text = validityDetailText(
      {
        before: state(true, null, "2026-10-10T00:00:00Z"),
        after: state(true, null, "2027-03-31T21:59:59Z"),
        reason: "checked",
      },
      words,
    );
    expect(text).toBe("Until: 2026-10-10 → 2027-03-31 · Reason: checked");
  });

  it("names invalidation and a removed date", () => {
    const text = validityDetailText(
      { before: state(true, null, "2026-10-10T00:00:00Z"), after: state(false, null, null) },
      words,
    );
    expect(text).toBe("Valid: yes → no · Until: 2026-10-10 → none");
  });

  it("is null for a row that is no validity change", () => {
    expect(validityDetailText({ title: "x" }, words)).toBeNull();
    expect(validityDetailText({ before: "a", after: 1 }, words)).toBeNull();
  });
});
