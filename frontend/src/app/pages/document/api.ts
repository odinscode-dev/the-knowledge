import { Injectable, inject } from "@angular/core";
import * as v from "valibot";
import { Api } from "../../api/http";
import { list } from "../../lib/schemas";
import { type Attachment, attachmentSchema } from "../knowledge/schemas";
import {
  type DocumentRelation,
  type DocumentVersion,
  documentRelationSchema,
  documentVersionSchema,
  type RelationEnd,
} from "./schemas";

export type { DocumentRelation, DocumentVersion, RelationEnd };

export interface DocumentUpdate {
  title: string;
  text: string;
  /** Sent back unchanged: an empty one would drop how the text is rendered. */
  content_type: string;
  /** The passages to keep, concatenated in order exactly the text; null lets the server split. */
  chunks: string[] | null;
}

/** What to change about a document's validity; a field left out stays, a date set to null goes. */
export interface ValidityChange {
  valid?: boolean;
  valid_from?: string | null;
  valid_until?: string | null;
  /** Why, for the audit log. */
  reason?: string;
}

const id = encodeURIComponent;

function url(documentId: string, rest = ""): string {
  return `/api/v1/documents/${id(documentId)}${rest}`;
}

/** The calls of a document's own page: change, delete, history, attachments, relations. */
@Injectable({ providedIn: "root" })
export class DocumentApi {
  private readonly api = inject(Api);

  /** Replaces title and text; the server archives the state it replaces as a version. */
  update(documentId: string, change: DocumentUpdate): Promise<void> {
    const body = {
      title: change.title,
      text: change.text,
      content_type: change.content_type,
      ...(change.chunks === null ? {} : { chunks: change.chunks }),
    };
    return this.api.send("PUT", url(documentId), body, "could not save the document");
  }

  /** Moves a document into the trash; restorable until it is removed for good. */
  delete(documentId: string): Promise<void> {
    return this.api.send("DELETE", url(documentId), undefined, "could not delete the document");
  }

  /** Approves a draft (admin/supervisor). */
  approve(documentId: string): Promise<void> {
    return this.api.send("POST", url(documentId, "/approve"), undefined, "could not approve");
  }

  /** Rejects a draft with the reason (admin/supervisor); a revision puts it back to waiting. */
  reject(documentId: string, reason: string): Promise<void> {
    return this.api.send("POST", url(documentId, "/reject"), { reason }, "could not reject");
  }

  async versions(documentId: string): Promise<DocumentVersion[]> {
    const body = await this.api.get(
      url(documentId, "/versions"),
      v.object({ versions: list(documentVersionSchema) }),
      "could not load versions",
    );
    return body.versions;
  }

  version(documentId: string, version: number): Promise<DocumentVersion> {
    return this.api.get(
      url(documentId, `/versions/${version}`),
      documentVersionSchema,
      "could not load the version",
    );
  }

  /** Makes an archived version current again; the state it replaces is archived in turn. */
  restoreVersion(documentId: string, version: number): Promise<void> {
    return this.api.send(
      "POST",
      url(documentId, `/versions/${version}/restore`),
      undefined,
      "could not restore the version",
    );
  }

  /** Removes one archived version permanently (admin/supervisor). */
  purgeVersion(documentId: string, version: number): Promise<void> {
    return this.api.send(
      "DELETE",
      url(documentId, `/versions/${version}`),
      undefined,
      "could not delete the version",
    );
  }

  uploadAttachment(documentId: string, file: File): Promise<Attachment> {
    const form = new FormData();
    form.set("file", file, file.name);
    return this.api.post(
      url(documentId, "/attachments"),
      form,
      attachmentSchema,
      "could not attach the file",
    );
  }

  deleteAttachment(documentId: string, attachmentId: string): Promise<void> {
    return this.api.send(
      "DELETE",
      url(documentId, `/attachments/${id(attachmentId)}`),
      undefined,
      "could not delete the attachment",
    );
  }

  async relations(documentId: string): Promise<DocumentRelation[]> {
    const body = await this.api.get(
      url(documentId, "/relations"),
      v.object({ relations: list(documentRelationSchema) }),
      "could not load relations",
    );
    return body.relations;
  }

  /** Invalidates or reinstates a document and moves its dates. Not an edit: no new version. */
  changeValidity(documentId: string, change: ValidityChange): Promise<void> {
    return this.api.send(
      "PUT",
      url(documentId, "/validity"),
      change,
      "could not change the validity",
    );
  }
}
