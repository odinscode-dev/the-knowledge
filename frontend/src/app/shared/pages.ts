import type { I18n } from "../i18n/i18n";

/** "S. 18" or "S. 18–19" for a passage's printed pages; "" when none are known. */
export function pagesLabel(i18n: I18n, from?: number, to?: number): string {
  if (!from) return "";
  if (to && to > from) return i18n.t("source.pages", { from, to });
  return i18n.t("source.page", { page: from });
}
