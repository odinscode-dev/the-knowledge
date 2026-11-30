import { Injectable, inject } from "@angular/core";
import * as v from "valibot";
import { list } from "../lib/schemas";
import { Api } from "./http";

const sectionSchema = v.object({
  id: v.string(),
  title: v.string(),
  level: v.picklist([1, 2, 3]),
  chapter: v.string(),
  markdown: v.string(),
});
export type HandbookSection = v.InferOutput<typeof sectionSchema>;

const handbookSchema = v.object({ lang: v.string(), sections: list(sectionSchema) });
export type Handbook = v.InferOutput<typeof handbookSchema>;

/** The handbook: every function explained, in the interface language where it exists. */
@Injectable({ providedIn: "root" })
export class HandbookApi {
  private readonly api = inject(Api);

  get(lang: string): Promise<Handbook> {
    return this.api.get(
      `/api/v1/handbook?lang=${encodeURIComponent(lang)}`,
      handbookSchema,
      "could not load the handbook",
    );
  }
}
