import { describe, expect, it } from "vitest";
import { countChanges, diffLines, withContext } from "./lineDiff";

const kinds = (before: string, after: string) =>
  diffLines(before, after).map(
    (l) => `${l.kind === "same" ? " " : l.kind === "add" ? "+" : "-"}${l.text}`,
  );

describe("diffLines", () => {
  it("identical texts are all unchanged", () => {
    expect(kinds("a\nb", "a\nb")).toEqual([" a", " b"]);
  });

  it("marks an added and a removed line in place", () => {
    expect(kinds("a\nb\nc", "a\nB\nc")).toEqual([" a", "-b", "+B", " c"]);
    expect(kinds("a\nc", "a\nb\nc")).toEqual([" a", "+b", " c"]);
    expect(kinds("a\nb\nc", "a\nc")).toEqual([" a", "-b", " c"]);
  });

  it("finds the common lines between changes", () => {
    expect(kinds("1\nx\n2\ny\n3", "1\n2\nz\n3")).toEqual([" 1", "-x", " 2", "-y", "+z", " 3"]);
  });

  it("an empty side is all added or all removed", () => {
    expect(kinds("", "a\nb")).toEqual(["+a", "+b"]);
    expect(kinds("a\nb", "")).toEqual(["-a", "-b"]);
    expect(kinds("", "")).toEqual([]);
  });

  it("treats CRLF like LF", () => {
    expect(kinds("a\r\nb", "a\nb")).toEqual([" a", " b"]);
  });

  it("a middle too large to match is shown as removed then added", () => {
    const before = Array.from({ length: 2100 }, (_, i) => `a${i}`).join("\n");
    const after = Array.from({ length: 2100 }, (_, i) => `b${i}`).join("\n");
    const diff = diffLines(before, after);
    expect(diff.slice(0, 2100).every((l) => l.kind === "del")).toBe(true);
    expect(diff.slice(2100).every((l) => l.kind === "add")).toBe(true);
  });

  it("reconstructs both sides from the diff", () => {
    const before = "one\ntwo\nthree\nfour\nfive";
    const after = "one\n2\nthree\nfive\nsix";
    const diff = diffLines(before, after);
    expect(
      diff
        .filter((l) => l.kind !== "add")
        .map((l) => l.text)
        .join("\n"),
    ).toBe(before);
    expect(
      diff
        .filter((l) => l.kind !== "del")
        .map((l) => l.text)
        .join("\n"),
    ).toBe(after);
  });
});

describe("withContext", () => {
  it("folds long unchanged runs into a gap and keeps context around changes", () => {
    const before = Array.from({ length: 20 }, (_, i) => `l${i}`).join("\n");
    const after = before.replace("l10", "CHANGED");
    const items = withContext(diffLines(before, after), 2);
    expect(items[0]).toEqual({ kind: "gap", count: 8 });
    expect(items.at(-1)).toEqual({ kind: "gap", count: 7 });
    const shown = items.filter((i) => i.kind !== "gap");
    expect(shown).toHaveLength(2 + 2 + 1 + 1);
  });

  it("no change leaves one gap over everything", () => {
    expect(withContext(diffLines("a\nb\nc", "a\nb\nc"))).toEqual([{ kind: "gap", count: 3 }]);
  });
});

describe("countChanges", () => {
  it("counts added and removed lines", () => {
    expect(countChanges(diffLines("a\nb", "a\nc\nd"))).toEqual({ added: 2, removed: 1 });
  });
});
