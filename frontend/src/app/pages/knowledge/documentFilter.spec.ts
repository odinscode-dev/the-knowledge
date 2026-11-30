import { describe, expect, it } from "vitest";
import { NO_FILTER, staysAfterApproval, staysAfterRejection } from "./documentFilter";

describe("staysAfterApproval", () => {
  it("drops an approved document from the lists of documents waiting or rejected", () => {
    expect(staysAfterApproval({ ...NO_FILTER, status: "pending" })).toBe(false);
    expect(staysAfterApproval({ ...NO_FILTER, status: "rejected" })).toBe(false);
    expect(
      staysAfterApproval({ status: "pending", validity: "current", attachments: "with" }),
    ).toBe(false);
  });

  it("keeps it when the list is not narrowed to documents without approval", () => {
    expect(staysAfterApproval(NO_FILTER)).toBe(true);
    expect(staysAfterApproval({ ...NO_FILTER, status: "approved" })).toBe(true);
    expect(staysAfterApproval({ ...NO_FILTER, validity: "expiring" })).toBe(true);
    expect(staysAfterApproval({ ...NO_FILTER, attachments: "without" })).toBe(true);
  });
});

describe("staysAfterRejection", () => {
  it("drops a rejected document from the list of documents waiting for approval only", () => {
    expect(staysAfterRejection({ ...NO_FILTER, status: "pending" })).toBe(false);
    expect(staysAfterRejection({ ...NO_FILTER, status: "rejected" })).toBe(true);
    expect(staysAfterRejection(NO_FILTER)).toBe(true);
    expect(staysAfterRejection({ ...NO_FILTER, validity: "lapsed" })).toBe(true);
  });
});
