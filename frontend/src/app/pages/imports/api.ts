import { Injectable, inject } from "@angular/core";
import * as v from "valibot";
import { Api } from "../../api/http";
import { list, maybe } from "../../lib/schemas";

export const IMPORT_STATES = ["queued", "processing", "ready", "failed", "done"] as const;
export type ImportState = (typeof IMPORT_STATES)[number];

const bookSchema = v.object({ title: v.string(), edition: v.string() });
export type Book = v.InferOutput<typeof bookSchema>;

const summarySchema = v.object({
  id: v.string(),
  title: v.string(),
  book: v.optional(bookSchema),
  first_page: v.number(),
  departments: v.pipe(
    v.nullable(list(v.string())),
    v.transform((l) => l ?? []),
  ),
  status: v.picklist(IMPORT_STATES),
  progress: v.optional(v.string(), ""),
  error: v.optional(v.string(), ""),
  files: v.number(),
  pages: v.number(),
  low_confidence: v.number(),
  document_id: v.optional(v.string(), ""),
  created_at: v.string(),
});
export type ImportSummary = v.InferOutput<typeof summarySchema>;

const pageSchema = v.object({
  position: v.number(),
  filename: v.string(),
  file_page: v.number(),
  printed_page: v.number(),
  page_override: maybe(v.number()),
  skip: v.boolean(),
  text: v.string(),
  from_pdf: v.boolean(),
  confidence: maybe(v.number()),
  low_confidence: v.boolean(),
  check_formulas: v.optional(v.boolean(), false),
  corrected: v.boolean(),
  has_image: v.boolean(),
});
export type ImportPage = v.InferOutput<typeof pageSchema>;

const detailSchema = v.object({ ...summarySchema.entries, pages: list(pageSchema) });
export type ImportDetail = v.InferOutput<typeof detailSchema>;

export interface NewImport {
  readonly files: readonly File[];
  readonly title: string;
  readonly book: Book | null;
  readonly firstPage: number;
  readonly departments: readonly string[];
}

export interface PageChange {
  readonly text?: string;
  readonly printed_page?: number;
  readonly clear_printed_page?: boolean;
  readonly skip?: boolean;
}

const id = encodeURIComponent;

/** Scan imports: scans and photos read page by page into a document. */
@Injectable({ providedIn: "root" })
export class ImportsApi {
  private readonly api = inject(Api);

  async list(): Promise<ImportSummary[]> {
    const body = await this.api.get(
      "/api/v1/imports",
      v.object({ imports: list(summarySchema) }),
      "could not load the imports",
    );
    return body.imports;
  }

  get(importId: string): Promise<ImportDetail> {
    return this.api.get(
      `/api/v1/imports/${id(importId)}`,
      detailSchema,
      "could not load the import",
    );
  }

  async books(): Promise<Book[]> {
    const body = await this.api.get(
      "/api/v1/books",
      v.object({
        books: list(v.object({ title: v.string(), edition: v.string(), documents: v.number() })),
      }),
      "could not load the books",
    );
    return body.books;
  }

  create(n: NewImport): Promise<ImportSummary> {
    const form = new FormData();
    form.append(
      "meta",
      JSON.stringify({
        title: n.title,
        book: n.book,
        first_page: n.firstPage,
        departments: n.departments,
      }),
    );
    for (const f of n.files) form.append("files", f, f.name);
    return this.api.post("/api/v1/imports", form, summarySchema, "upload failed");
  }

  updatePage(importId: string, position: number, change: PageChange): Promise<ImportPage> {
    return this.api.patch(
      `/api/v1/imports/${id(importId)}/pages/${position}`,
      change,
      pageSchema,
      "could not save the page",
    );
  }

  image(importId: string, position: number): Promise<Blob> {
    return this.api.blob(
      `/api/v1/imports/${id(importId)}/pages/${position}/image`,
      "could not load the picture",
    );
  }

  async store(importId: string, title: string, departments: readonly string[]): Promise<string> {
    const body = await this.api.post(
      `/api/v1/imports/${id(importId)}/store`,
      { title, departments },
      v.object({ document_id: v.string() }),
      "could not store the import",
    );
    return body.document_id;
  }

  remove(importId: string): Promise<void> {
    return this.api.send(
      "DELETE",
      `/api/v1/imports/${id(importId)}`,
      undefined,
      "could not delete the import",
    );
  }
}
