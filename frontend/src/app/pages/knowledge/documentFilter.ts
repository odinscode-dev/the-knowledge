// The document filters the list and the search share (backend
// internal/docfilter). "" means no filter.
export type StatusFilter = "" | "approved" | "pending" | "rejected";
export type ValidityFilter = "" | "current" | "expiring" | "lapsed" | "expired" | "invalid";
export type AttachmentsFilter = "" | "with" | "without";

export interface DocumentFilter {
  status: StatusFilter;
  validity: ValidityFilter;
  attachments: AttachmentsFilter;
}

export const NO_FILTER: DocumentFilter = { status: "", validity: "", attachments: "" };

// The values offered, in the order they are listed; "" (all) comes first.
export const STATUS_VALUES: readonly StatusFilter[] = ["", "approved", "pending", "rejected"];
export const VALIDITY_VALUES: readonly ValidityFilter[] = [
  "",
  "current",
  "expiring",
  "lapsed",
  "expired",
  "invalid",
];
export const ATTACHMENTS_VALUES: readonly AttachmentsFilter[] = ["", "with", "without"];

// How far ahead "expiring" looks (backend docfilter.ExpiringDays).
export const EXPIRING_DAYS = 30;

// Adds the set filters to a list request's query string.
export function appendFilterParams(params: URLSearchParams, filter: DocumentFilter): void {
  if (filter.status !== "") params.set("status", filter.status);
  if (filter.validity !== "") params.set("validity", filter.validity);
  if (filter.attachments !== "") params.set("attachments", filter.attachments);
}

// Whether a document that was just approved still belongs in a list narrowed by
// this filter. Approving takes it out of "waiting for approval" and out of
// "rejected" (a rejected document may be approved as it is); every other
// filter ignores it, and with none the document stays, now marked approved.
export function staysAfterApproval(filter: DocumentFilter): boolean {
  return filter.status !== "pending" && filter.status !== "rejected";
}

// The same for a document that was just rejected: it leaves "waiting for
// approval" (it joins "rejected", which it was not part of) and stays elsewhere.
export function staysAfterRejection(filter: DocumentFilter): boolean {
  return filter.status !== "pending";
}
