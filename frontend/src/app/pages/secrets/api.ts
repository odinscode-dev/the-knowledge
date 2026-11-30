import { Injectable, inject } from "@angular/core";
import * as v from "valibot";
import { Api } from "../../api/http";
import { list, maybe } from "../../lib/schemas";

/** One of my secrets, never with its value (internal/secrets). */
const SecretSchema = v.object({
  id: v.string(),
  name: v.string(),
  description: v.string(),
  inject_kind: v.picklist(["header", "query", "ssh"]),
  inject_name: v.string(),
  inject_format: v.string(),
  allowed_hosts: list(v.string()),
  /** SSH host keys remembered from the first connection, host -> fingerprint. */
  host_keys: v.optional(v.record(v.string(), v.string()), {}),
  created_at: v.string(),
  updated_at: v.string(),
  last_used_at: maybe(v.string()),
});
export type Secret = v.InferOutput<typeof SecretSchema>;

/** What the form sends; an empty value on a change keeps the stored one. */
export interface SecretInput {
  name: string;
  description: string;
  value: string;
  inject_kind: "header" | "query" | "ssh";
  inject_name: string;
  inject_format: string;
  allowed_hosts: string[];
}

const id = encodeURIComponent;

/**
 * Access keys for other services that my agent uses through TK without seeing them. Managed from
 * the web interface only; the backend refuses every token (internal/httpapi/secrets_http.go).
 */
@Injectable({ providedIn: "root" })
export class SecretsApi {
  private readonly api = inject(Api);

  list(): Promise<{ secrets: Secret[]; available: boolean }> {
    return this.api.get(
      "/api/v1/secrets",
      v.object({ secrets: list(SecretSchema), available: v.boolean() }),
      "could not load the secrets",
    );
  }

  create(input: SecretInput): Promise<Secret> {
    return this.api.post("/api/v1/secrets", input, SecretSchema, "could not store the secret");
  }

  update(secretId: string, input: SecretInput): Promise<Secret> {
    return this.api.patch(
      `/api/v1/secrets/${id(secretId)}`,
      input,
      SecretSchema,
      "could not change the secret",
    );
  }

  delete(secretId: string): Promise<void> {
    return this.api.send(
      "DELETE",
      `/api/v1/secrets/${id(secretId)}`,
      undefined,
      "could not delete the secret",
    );
  }
}
