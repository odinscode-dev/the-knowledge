import { describe, expect, it } from "vitest";
import type { DocumentDetail } from "../knowledge/api";
import { draftFrom, newPassage, updateFrom } from "./editDraft";

function detail(text: string | null, chunks: string[]): DocumentDetail {
  return {
    document_id: "d1",
    title: "Prüfplan",
    departments: [],
    approved: true,
    rejected: false,
    valid: true,
    expired: false,
    chunk_count: chunks.length,
    created_at: "2026-09-01T00:00:00Z",
    updated_at: "2026-09-01T00:00:00Z",
    graph_status: "ok",
    version_counter: 0,
    text,
    chunks: chunks.map((content, chunk_index) => ({ chunk_index, content })),
    permissions: { edit: true, approve: false, reject: false, purge_versions: false },
  };
}

describe("draftFrom", () => {
  it("edits passage by passage when the passages are exactly the text", () => {
    const draft = draftFrom(
      detail("# A\n\nerster\n\n# B\n\nzweiter", ["# A\n\nerster\n\n", "# B\n\nzweiter"]),
    );
    expect(draft.mode).toBe("passages");
    if (draft.mode === "passages") {
      expect(draft.passages.map((p) => p.content)).toEqual(["# A\n\nerster\n\n", "# B\n\nzweiter"]);
    }
  });

  it("edits the whole text when the passages overlap or leave gaps", () => {
    const draft = draftFrom(detail("eins zwei drei", ["eins zwei", "zwei drei"]));
    expect(draft).toEqual({ mode: "text", title: "Prüfplan", text: "eins zwei drei" });
  });

  it("edits the passages of a document stored without its text", () => {
    expect(draftFrom(detail(null, ["nur", "Passagen"])).mode).toBe("passages");
  });
});

describe("updateFrom", () => {
  it("sends the passages and their concatenation, with the outer ends trimmed", () => {
    const outcome = updateFrom(
      {
        mode: "passages",
        title: " Neu ",
        passages: [newPassage("\n eins\n\n"), newPassage("zwei \n")],
      },
      "text/markdown",
    );
    expect(outcome).toEqual({
      update: {
        title: "Neu",
        text: "eins\n\nzwei",
        content_type: "text/markdown",
        chunks: ["eins\n\n", "zwei"],
      },
    });
  });

  it("lets the server split a text draft", () => {
    expect(updateFrom({ mode: "text", title: "T", text: "Text" }, "")).toEqual({
      update: { title: "T", text: "Text", content_type: "", chunks: null },
    });
  });

  it("names what keeps a draft from being saved", () => {
    expect(updateFrom({ mode: "text", title: "  ", text: "x" }, "")).toEqual({
      problem: { kind: "emptyTitle" },
    });
    expect(
      updateFrom(
        { mode: "passages", title: "T", passages: [newPassage("a"), newPassage(" \n")] },
        "",
      ),
    ).toEqual({ problem: { kind: "emptyPassage", number: 2 } });
    expect(updateFrom({ mode: "text", title: "T", text: "\n" }, "")).toEqual({
      problem: { kind: "emptyText" },
    });
  });
});
