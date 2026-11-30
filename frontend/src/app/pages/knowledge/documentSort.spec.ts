import { describe, expect, it } from "vitest";
import { DEFAULT_SORT, fromSorting, toSorting } from "./documentSort";

describe("documentSort", () => {
  it("round-trips every sort key and direction", () => {
    for (const sort of ["title", "updated", "created"] as const) {
      for (const order of ["asc", "desc"] as const) {
        expect(fromSorting(toSorting(sort, order))).toEqual({ sort, order });
      }
    }
  });

  it("falls back to the default for a cleared or unknown sort", () => {
    expect(fromSorting([])).toEqual(DEFAULT_SORT);
    expect(fromSorting([{ id: "departments", desc: false }])).toEqual(DEFAULT_SORT);
  });
});
