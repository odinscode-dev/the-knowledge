import { describe, expect, it } from "vitest";
import { lapseOf } from "./lapse";

const inForce = { valid: true, expired: false };

describe("lapseOf", () => {
  it("is null for a document that applies", () => {
    expect(lapseOf(inForce)).toBeNull();
    expect(lapseOf({ ...inForce, valid_until: "2030-01-01T00:00:00Z" })).toBeNull();
  });

  it("names an expired document by its end date", () => {
    expect(lapseOf({ valid: true, expired: true, valid_until: "2026-08-01T21:59:59Z" })).toEqual({
      kind: "expired",
      since: "2026-08-01T21:59:59Z",
      by: null,
      reason: null,
    });
  });

  it("names an invalidated document by when, who and why", () => {
    expect(
      lapseOf({
        valid: false,
        expired: false,
        invalidated_at: "2026-09-30T10:00:00Z",
        invalidated_by_name: "Alex",
        invalidated_reason: "replaced",
      }),
    ).toEqual({ kind: "invalid", since: "2026-09-30T10:00:00Z", by: "Alex", reason: "replaced" });
  });

  it("keeps the hand decision when the document is also expired", () => {
    const lapse = lapseOf({ valid: false, expired: true, valid_until: "2026-08-01T00:00:00Z" });
    expect(lapse?.kind).toBe("invalid");
  });

  it("does not make up what was never recorded", () => {
    expect(lapseOf({ valid: false, expired: false })).toEqual({
      kind: "invalid",
      since: null,
      by: null,
      reason: null,
    });
    expect(
      lapseOf({ valid: false, expired: false, invalidated_reason: "", invalidated_by_name: "" })
        ?.reason,
    ).toBeNull();
  });
});
