/**
 * Narrows `value` to one of the listed strings. The check is a real one, so a list of allowed
 * values can stay typed as its members and still be searched with an arbitrary string, without
 * casting either side.
 */
export function isOneOf<T extends string>(values: readonly T[], value: unknown): value is T {
  return typeof value === "string" && values.some((candidate) => candidate === value);
}

/** The element for a key from a list, or `undefined` when the key is not a member. */
export function pickOneOf<T extends string>(values: readonly T[], value: unknown): T | undefined {
  return values.find((candidate) => candidate === value);
}
