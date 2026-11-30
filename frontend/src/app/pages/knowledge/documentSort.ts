import type { DataGridSorting } from "@odinscode/carbide-ng-core";
import type { DocumentSort, SortOrder } from "./api";

// The order the browse table starts in: by title, A to Z — a department read
// like a register.
export const DEFAULT_SORT: { sort: DocumentSort; order: SortOrder } = {
  sort: "title",
  order: "asc",
};

const SORTS: readonly DocumentSort[] = ["title", "updated", "created"];

// Table column id per sort key; the table's sortable columns carry these ids.
const COLUMN_OF: Record<DocumentSort, string> = {
  title: "title",
  updated: "updated",
  created: "created",
};

// The DataGrid's sorting state for a server-side sort.
export function toSorting(sort: DocumentSort, order: SortOrder): DataGridSorting {
  return [{ id: COLUMN_OF[sort], desc: order === "desc" }];
}

// The server-side sort for the DataGrid's sorting state. The grid sorts
// nothing itself (manualSorting): with keyset paging only the server knows the
// whole order. A cleared sort (the grid's third click) returns to the default.
export function fromSorting(sorting: DataGridSorting): { sort: DocumentSort; order: SortOrder } {
  const first = sorting[0];
  if (first === undefined) return DEFAULT_SORT;
  const sort = SORTS.find((k) => COLUMN_OF[k] === first.id);
  if (sort === undefined) return DEFAULT_SORT;
  return { sort, order: first.desc ? "desc" : "asc" };
}
