import type { ParamMap, Params } from "@angular/router";
import { pickOneOf } from "../../lib/guards";
import type { DocumentSort, SortOrder } from "./api";
import {
  ATTACHMENTS_VALUES,
  type DocumentFilter,
  NO_FILTER,
  STATUS_VALUES,
  VALIDITY_VALUES,
} from "./documentFilter";
import { DEFAULT_SORT } from "./documentSort";

/**
 * What the knowledge page shows. The address carries all of it (`/search?q=…&dept=…`), so a
 * link can be shared, back and forward move between searches, and a reload lands where it was.
 */
export interface KnowledgeView {
  query: string;
  /** The ticked departments; `null` means all of them. */
  deptIds: readonly string[] | null;
  sort: { sort: DocumentSort; order: SortOrder };
  filter: DocumentFilter;
}

export const INITIAL_VIEW: KnowledgeView = {
  query: "",
  deptIds: null,
  sort: DEFAULT_SORT,
  filter: NO_FILTER,
};

const SORTS: readonly DocumentSort[] = ["title", "updated", "created"];
const ORDERS: readonly SortOrder[] = ["asc", "desc"];

/** The view an address stands for; anything it does not name is the default. */
export function viewFromParams(params: ParamMap): KnowledgeView {
  const dept = params.get("dept");
  return {
    query: params.get("q") ?? "",
    // Absent: every department; present but empty: none ticked.
    deptIds: dept === null ? null : dept.split(",").filter((id) => id !== ""),
    sort: {
      sort: pickOneOf(SORTS, params.get("sort")) ?? DEFAULT_SORT.sort,
      order: pickOneOf(ORDERS, params.get("order")) ?? DEFAULT_SORT.order,
    },
    filter: {
      status: pickOneOf(STATUS_VALUES, params.get("status")) ?? NO_FILTER.status,
      validity: pickOneOf(VALIDITY_VALUES, params.get("validity")) ?? NO_FILTER.validity,
      attachments:
        pickOneOf(ATTACHMENTS_VALUES, params.get("attachments")) ?? NO_FILTER.attachments,
    },
  };
}

/** The query parameters of a view: only what differs from the default, `null` removes one. */
export function viewToParams(view: KnowledgeView): Params {
  return {
    q: view.query === "" ? null : view.query,
    dept: view.deptIds === null ? null : view.deptIds.join(","),
    sort: view.sort.sort === DEFAULT_SORT.sort ? null : view.sort.sort,
    order: view.sort.order === DEFAULT_SORT.order ? null : view.sort.order,
    status: view.filter.status === "" ? null : view.filter.status,
    validity: view.filter.validity === "" ? null : view.filter.validity,
    attachments: view.filter.attachments === "" ? null : view.filter.attachments,
  };
}
