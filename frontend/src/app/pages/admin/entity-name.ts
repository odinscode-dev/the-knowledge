import type { MessageKey, Params } from "../../i18n/translate";

// Shared naming rules for department and group names — mirrors the backend
// checks in backend/internal/httpapi/naming.go so a bad name is caught before
// the round trip, not just after.

export const MAX_ENTITY_NAME_LENGTH = 60;

const ENTITY_NAME_PATTERN = /^[A-Za-z0-9 _-]+$/;

/**
 * Returns the error for an invalid name, in the language `t` speaks, or null if
 * it is valid.
 */
export function entityNameError(
  t: (key: MessageKey, params?: Params) => string,
  rawName: string,
): string | null {
  const name = rawName.trim();
  if (name === "") return t("admin.name.required");
  if (name.length > MAX_ENTITY_NAME_LENGTH) {
    return t("admin.name.tooLong", { max: MAX_ENTITY_NAME_LENGTH });
  }
  if (!ENTITY_NAME_PATTERN.test(name)) return t("admin.name.chars");
  return null;
}
