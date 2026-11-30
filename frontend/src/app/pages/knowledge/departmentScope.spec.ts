import { describe, expect, it } from "vitest";
import { departmentScope, sameScope, selectedDepartments } from "./departmentScope";

const ALL = [{ id: "a" }, { id: "b" }, { id: "c" }];

describe("selectedDepartments", () => {
  it("nothing chosen yet means every department", () => {
    expect(selectedDepartments(ALL, null)).toEqual(["a", "b", "c"]);
  });

  it("counts an id given twice once", () => {
    expect(selectedDepartments(ALL, ["a", "a", "b"])).toEqual(["a", "b"]);
  });

  it("drops ids of departments that do not exist (any more)", () => {
    expect(selectedDepartments(ALL, ["a", "gone"])).toEqual(["a"]);
  });

  it("drops empty ids and keeps the department list's order", () => {
    expect(selectedDepartments(ALL, ["c", "", "a"])).toEqual(["a", "c"]);
  });

  it("only deduplicates while the departments are not known", () => {
    expect(selectedDepartments([], ["x", "x", "y"])).toEqual(["x", "y"]);
  });
});

describe("departmentScope", () => {
  it("is unscoped when nothing was chosen", () => {
    expect(departmentScope(ALL, null)).toBeUndefined();
  });

  it("is unscoped when exactly every department is ticked", () => {
    expect(departmentScope(ALL, ["c", "b", "a"])).toBeUndefined();
  });

  it("does not take duplicates for all departments", () => {
    // Three ids for three departments, but only two distinct ones.
    expect(departmentScope(ALL, ["a", "a", "b"])).toEqual(["a", "b"]);
  });

  it("does not take a stale id for all departments", () => {
    expect(departmentScope(ALL, ["a", "b", "gone"])).toEqual(["a", "b"]);
  });

  it("keeps an emptied selection empty", () => {
    expect(departmentScope(ALL, [])).toEqual([]);
    expect(departmentScope(ALL, [""])).toEqual([]);
  });

  it("scopes to nothing when only stale ids are left", () => {
    expect(departmentScope(ALL, ["gone", "gone"])).toEqual([]);
  });

  it("all departments plus duplicates and stale ids is still all", () => {
    expect(departmentScope(ALL, ["a", "b", "c", "a", "gone"])).toBeUndefined();
  });

  it("is unscoped while the departments are not known", () => {
    expect(departmentScope([], ["a"])).toBeUndefined();
  });
});

describe("sameScope", () => {
  it("compares by content", () => {
    expect(sameScope(["a", "b"], ["a", "b"])).toBe(true);
    expect(sameScope(["a"], ["a", "b"])).toBe(false);
    expect(sameScope(undefined, undefined)).toBe(true);
    expect(sameScope(undefined, [])).toBe(false);
  });
});
