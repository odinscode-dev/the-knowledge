import type { BadgeStatus } from "@odinscode/carbide-ng-core";
import type { MessageKey } from "../../i18n/translate";

/** What decides the badges of a document: the same fields in a list row, a hit and the detail. */
export interface DocumentState {
  approved: boolean;
  rejected?: boolean | undefined;
  valid: boolean;
  expired: boolean;
}

export interface StateBadge {
  readonly status: BadgeStatus;
  readonly label: MessageKey;
}

/** The badges for a document that needs attention; none for an ordinary, valid one. */
export function stateBadges(doc: DocumentState): StateBadge[] {
  const badges: StateBadge[] = [];
  if (doc.rejected === true) badges.push({ status: "negative", label: "knowledge.list.rejected" });
  else if (!doc.approved) badges.push({ status: "info", label: "knowledge.list.pending" });
  if (!doc.valid) badges.push({ status: "negative", label: "knowledge.lapse.invalid" });
  else if (doc.expired) badges.push({ status: "critical", label: "knowledge.list.expired" });
  return badges;
}
