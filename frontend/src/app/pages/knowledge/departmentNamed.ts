import type { Department } from "./api";

// The department a search term names exactly — its name, or the label the
// interface shows for it (the reserved Public/Unassigned have translated
// labels) — ignoring case and surrounding space, or null. Deliberately exact:
// a term that merely resembles a department is a search, not a request to
// open one.
export function departmentNamed(
  query: string,
  departments: readonly Department[],
  labelOf: (department: Department) => string,
): Department | null {
  const wanted = query.trim().toLocaleLowerCase();
  if (wanted === "") return null;
  return (
    departments.find(
      (d) =>
        d.name.trim().toLocaleLowerCase() === wanted ||
        labelOf(d).trim().toLocaleLowerCase() === wanted,
    ) ?? null
  );
}
