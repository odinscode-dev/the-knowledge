// Building blocks for the schemas of the backend's answers.

import * as v from "valibot";

/**
 * A list as the backend writes it: Go marshals a slice that was never filled as `null`, not as
 * `[]`. Both are an empty list here. The key itself is always there.
 */
export function list<TItem extends v.GenericSchema>(item: TItem) {
  return v.pipe(
    v.nullable(v.array(item)),
    v.transform((items) => items ?? []),
  );
}

/** A field the backend leaves out or sets to `null` when there is nothing to say. */
export function maybe<TSchema extends v.GenericSchema>(schema: TSchema) {
  return v.optional(v.nullable(schema));
}
