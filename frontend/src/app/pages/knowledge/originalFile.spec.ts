import { describe, expect, it } from "vitest";
import { documentFileUrl, documentPreviewUrl, isInlineViewable } from "./originalFile";

// The property that matters: never offer an inline preview for a format the
// browser cannot render faithfully — that's how "garbled bytes in an iframe"
// happens. Mirrors backend/internal/httpapi/files.go's isInlineSafe.
describe("isInlineViewable", () => {
  it("allows PDF", () => {
    expect(isInlineViewable("application/pdf")).toBe(true);
  });

  it("allows plain text and markdown", () => {
    expect(isInlineViewable("text/plain")).toBe(true);
    expect(isInlineViewable("text/markdown")).toBe(true);
  });

  it("rejects other text/* types — text/html would run script in the app's origin", () => {
    expect(isInlineViewable("text/csv")).toBe(false);
    expect(isInlineViewable("text/html")).toBe(false);
    expect(isInlineViewable("text/html; charset=utf-8")).toBe(false);
  });

  it("respects a charset parameter", () => {
    expect(isInlineViewable("text/plain; charset=utf-8")).toBe(true);
  });

  it("rejects Office formats — no gibberish in an iframe", () => {
    expect(
      isInlineViewable("application/vnd.openxmlformats-officedocument.wordprocessingml.document"),
    ).toBe(false);
    expect(
      isInlineViewable("application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"),
    ).toBe(false);
    expect(
      isInlineViewable("application/vnd.openxmlformats-officedocument.presentationml.presentation"),
    ).toBe(false);
  });

  it("rejects unknown binary types", () => {
    expect(isInlineViewable("application/octet-stream")).toBe(false);
  });

  it("rejects when there is no stored file", () => {
    expect(isInlineViewable(null)).toBe(false);
  });
});

describe("documentFileUrl", () => {
  it("builds the backend file endpoint for a document id", () => {
    expect(documentFileUrl("abc-123")).toBe("/api/v1/documents/abc-123/file");
  });

  it("URL-encodes the id", () => {
    expect(documentFileUrl("has space")).toBe("/api/v1/documents/has%20space/file");
  });
});

describe("documentPreviewUrl", () => {
  it("builds the backend preview endpoint for a document id", () => {
    expect(documentPreviewUrl("abc-123")).toBe("/api/v1/documents/abc-123/preview");
  });
});
