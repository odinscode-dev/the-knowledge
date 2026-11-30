/**
 * The department ids the person ticked, cleaned up: each id once, only ids of departments that
 * exist, in the order of the department list. An address can carry anything — an id twice, the
 * id of a department deleted since — and none of that may count as a ticked box.
 *
 * `wanted` null means nothing was chosen yet: every department. While the departments are not
 * known (`all` empty) the wanted ids cannot be checked and are only deduplicated.
 */
export function selectedDepartments(
  all: readonly { id: string }[],
  wanted: readonly string[] | null,
): string[] {
  if (wanted === null) return all.map((d) => d.id);
  const unique = new Set(wanted.filter((id) => id !== ""));
  if (all.length === 0) return [...unique];
  return all.map((d) => d.id).filter((id) => unique.has(id));
}

/**
 * What a search or list request is scoped to: `undefined` (no scoping, the fast default) only
 * when the ticked ids are exactly the set of all departments, or while the departments are not
 * known; otherwise the cleaned ids, `[]` when none is left (both lists then show nothing).
 */
export function departmentScope(
  all: readonly { id: string }[],
  wanted: readonly string[] | null,
): readonly string[] | undefined {
  if (all.length === 0) return undefined;
  const selected = selectedDepartments(all, wanted);
  // selected holds only known ids and each once, so equal size means the same set.
  return selected.length === all.length ? undefined : selected;
}

/** Two scopes ask for the same thing. */
export function sameScope(
  a: readonly string[] | undefined,
  b: readonly string[] | undefined,
): boolean {
  if (a === undefined || b === undefined) return a === b;
  return a.length === b.length && a.every((id, i) => id === b[i]);
}
