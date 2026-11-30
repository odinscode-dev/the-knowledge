import { Injectable, inject } from "@angular/core";
import * as v from "valibot";
import { Api } from "../../api/http";
import { list } from "../../lib/schemas";
import { appendFilterParams, type DocumentFilter, NO_FILTER } from "./documentFilter";
import {
  type AttachedGroup,
  type Attachment,
  attachedGroupSchema,
  attachmentSchema,
  type Department,
  type DocumentDepartmentRef,
  type DocumentDetail,
  type DocumentListPage,
  type DocumentListRow,
  type DocumentPermissions,
  departmentSchema,
  documentDepartmentRefSchema,
  documentDetailSchema,
  documentListPageSchema,
  type Group,
  groupSchema,
  type OrphanedDocument,
  orphanedDocumentSchema,
  type SearchHistoryEntry,
  type SearchResult,
  searchHistoryEntrySchema,
  searchResponseSchema,
  type UploadResult,
  uploadResultSchema,
} from "./schemas";

export type {
  AttachedGroup,
  Attachment,
  Department,
  DocumentDepartmentRef,
  DocumentDetail,
  DocumentListPage,
  DocumentListRow,
  DocumentPermissions,
  Group,
  OrphanedDocument,
  SearchHistoryEntry,
  SearchResult,
  UploadResult,
};

/** The column the document list is ordered by, and its direction. */
export type DocumentSort = "created" | "updated" | "title";
export type SortOrder = "asc" | "desc";

export interface SearchOutcome {
  results: SearchResult[];
  /**
   * True means the list is not guaranteed exhaustive: real full-text matches existed beyond what
   * the server's candidate pool could rank. Narrowing the query is the fix, not paging.
   */
  truncated: boolean;
}

export interface DocumentListQuery {
  /** Department ids; empty lists every department the caller may see. */
  departments: readonly string[];
  sort: DocumentSort;
  order: SortOrder;
  limit: number;
  filter: DocumentFilter;
  /** The `next_cursor` of the previous page, asked for with the same sort and order. */
  after?: string;
}

/** What the upload form collects. */
export interface UploadInput {
  file: File;
  title: string;
  createdByName: string;
  /** Department ids to file the document under; empty files it under `public`. */
  departmentIds: readonly string[];
  /** Admin/supervisor only: true files it as approved at once, false as waiting. */
  approveNow?: boolean;
}

const id = encodeURIComponent;

/** Documents, search and departments: what the knowledge pages read and write. */
@Injectable({ providedIn: "root" })
export class KnowledgeApi {
  private readonly api = inject(Api);

  /**
   * A hybrid search under the caller's session. Row-level security decides visibility, so an
   * empty result means "nothing there" or "nothing you may see" and the two cannot be told
   * apart, by design. `departments` undefined searches everything the caller may see; an
   * explicit array, an empty one included, scopes to exactly those ids. `signal` cancels it.
   */
  async search(
    query: string,
    limit: number,
    departments?: readonly string[],
    filter: DocumentFilter = NO_FILTER,
    signal?: AbortSignal,
  ): Promise<SearchOutcome> {
    const payload = {
      query,
      limit,
      ...(departments === undefined ? {} : { departments }),
      ...(filter.status === "" ? {} : { status: filter.status }),
      ...(filter.validity === "" ? {} : { validity: filter.validity }),
      ...(filter.attachments === "" ? {} : { attachments: filter.attachments }),
    };
    const body = await this.api.post(
      "/api/v1/search",
      payload,
      searchResponseSchema,
      "search failed",
      signal,
    );
    return { results: body.results, truncated: body.truncated };
  }

  /** The caller's own search history, newest first, capped at 8. */
  async searchHistory(): Promise<SearchHistoryEntry[]> {
    const body = await this.api.get(
      "/api/v1/search-history",
      v.object({ history: list(searchHistoryEntrySchema) }),
      "could not load search history",
    );
    return body.history;
  }

  async departments(): Promise<Department[]> {
    const body = await this.api.get(
      "/api/v1/departments",
      v.object({ departments: list(departmentSchema) }),
      "could not load departments",
    );
    return body.departments;
  }

  /** One page of the documents the caller may see, without a search term. */
  documentList(query: DocumentListQuery): Promise<DocumentListPage> {
    const params = new URLSearchParams({
      sort: query.sort,
      order: query.order,
      limit: String(query.limit),
    });
    for (const department of query.departments) params.append("department", department);
    appendFilterParams(params, query.filter);
    if (query.after !== undefined && query.after !== "") params.set("after", query.after);
    return this.api.get(
      `/api/v1/documents?${params.toString()}`,
      documentListPageSchema,
      "could not load documents",
    );
  }

  document(documentId: string): Promise<DocumentDetail> {
    return this.api.get(
      `/api/v1/documents/${id(documentId)}`,
      documentDetailSchema,
      "could not load the document",
    );
  }

  async documentDepartments(documentId: string): Promise<DocumentDepartmentRef[]> {
    const body = await this.api.get(
      `/api/v1/documents/${id(documentId)}/departments`,
      v.object({ departments: list(documentDepartmentRefSchema) }),
      "could not load document departments",
    );
    return body.departments;
  }

  assignDepartment(documentId: string, departmentId: string): Promise<void> {
    return this.api.send(
      "POST",
      `/api/v1/documents/${id(documentId)}/departments`,
      { department_id: departmentId },
      "could not assign department",
    );
  }

  unassignDepartment(documentId: string, departmentId: string): Promise<void> {
    return this.api.send(
      "DELETE",
      `/api/v1/documents/${id(documentId)}/departments/${id(departmentId)}`,
      undefined,
      "could not remove department",
    );
  }

  async attachments(documentId: string): Promise<Attachment[]> {
    const body = await this.api.get(
      `/api/v1/documents/${id(documentId)}/attachments`,
      v.object({ attachments: list(attachmentSchema) }),
      "could not load attachments",
    );
    return body.attachments;
  }

  /** The groups the caller may restrict a document to: the set the write rules would accept. */
  async writableGroups(): Promise<Group[]> {
    const body = await this.api.get(
      "/api/v1/groups",
      v.object({ groups: list(groupSchema) }),
      "could not load groups",
    );
    return body.groups;
  }

  /** Uploads a document under the caller's session (multipart). */
  upload(input: UploadInput): Promise<UploadResult> {
    const form = new FormData();
    form.set("file", input.file, input.file.name);
    if (input.title.trim() !== "") form.set("title", input.title.trim());
    if (input.createdByName.trim() !== "") form.set("created_by_name", input.createdByName.trim());
    // One repeated `departments` field per department; left out it means `public`.
    for (const department of input.departmentIds) form.append("departments", department);
    if (input.approveNow !== undefined) form.set("approve_now", String(input.approveNow));
    return this.api.post("/api/v1/documents", form, uploadResultSchema, "upload failed");
  }

  createDepartment(name: string, description: string): Promise<Department> {
    return this.api.post(
      "/api/v1/departments",
      { name, description },
      departmentSchema,
      "could not create department",
    );
  }

  /** Partial update; `approve` promotes a pending department (admin/supervisor). */
  updateDepartment(
    departmentId: string,
    patch: { name?: string; description?: string; approve?: boolean },
  ): Promise<Department> {
    return this.api.patch(
      `/api/v1/departments/${id(departmentId)}`,
      patch,
      departmentSchema,
      "could not update department",
    );
  }

  deleteDepartment(departmentId: string): Promise<void> {
    return this.api.send(
      "DELETE",
      `/api/v1/departments/${id(departmentId)}`,
      undefined,
      "could not delete department",
    );
  }

  attachGroup(departmentId: string, groupId: string): Promise<void> {
    return this.api.send(
      "POST",
      `/api/v1/departments/${id(departmentId)}/groups`,
      { group_id: groupId },
      "could not attach group",
    );
  }

  detachGroup(departmentId: string, groupId: string): Promise<void> {
    return this.api.send(
      "DELETE",
      `/api/v1/departments/${id(departmentId)}/groups/${id(groupId)}`,
      undefined,
      "could not detach group",
    );
  }

  async orphanedDocuments(): Promise<OrphanedDocument[]> {
    const body = await this.api.get(
      "/api/v1/orphaned-documents",
      v.object({ documents: list(orphanedDocumentSchema) }),
      "could not load orphaned documents",
    );
    return body.documents;
  }

  async departmentGroups(departmentId: string): Promise<AttachedGroup[]> {
    const body = await this.api.get(
      `/api/v1/departments/${id(departmentId)}/groups`,
      v.object({ groups: list(attachedGroupSchema) }),
      "could not load department groups",
    );
    return body.groups;
  }
}

/** The download URL of one attachment: a same-origin GET carrying the session cookie. */
export function attachmentDownloadUrl(documentId: string, attachmentId: string): string {
  return `/api/v1/documents/${id(documentId)}/attachments/${id(attachmentId)}`;
}
