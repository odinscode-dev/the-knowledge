import { convertToParamMap } from "@angular/router";
import { describe, expect, it } from "vitest";
import { INITIAL_VIEW, type KnowledgeView, viewFromParams, viewToParams } from "./view";

/** The address a view becomes, read back as the router would hand it over. */
function roundTrip(view: KnowledgeView): KnowledgeView {
  const params: Record<string, string> = {};
  for (const [key, value] of Object.entries(viewToParams(view))) {
    if (typeof value === "string") params[key] = value;
  }
  return viewFromParams(convertToParamMap(params));
}

describe("knowledge view and its address", () => {
  it("the default view needs no parameters", () => {
    expect(Object.values(viewToParams(INITIAL_VIEW)).every((v) => v === null)).toBe(true);
  });

  it("an empty address is the default view", () => {
    expect(viewFromParams(convertToParamMap({}))).toEqual(INITIAL_VIEW);
  });

  it("every part of a view survives the address", () => {
    const view: KnowledgeView = {
      query: "Eckenradien Abstände",
      deptIds: ["a", "b"],
      sort: { sort: "updated", order: "desc" },
      filter: { status: "pending", validity: "expiring", attachments: "with" },
    };
    expect(roundTrip(view)).toEqual(view);
  });

  it("no ticked department is not the same as all of them", () => {
    expect(viewFromParams(convertToParamMap({ dept: "" })).deptIds).toEqual([]);
    expect(viewFromParams(convertToParamMap({})).deptIds).toBeNull();
  });

  it("a value no filter offers reads as no filter", () => {
    const view = viewFromParams(convertToParamMap({ status: "bogus", sort: "nonsense" }));
    expect(view.filter.status).toBe("");
    expect(view.sort).toEqual(INITIAL_VIEW.sort);
  });
});
