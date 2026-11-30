import { Injectable, inject } from "@angular/core";
import * as v from "valibot";
import { Api } from "../../api/http";
import { list, maybe } from "../../lib/schemas";

export const TOKEN_SCOPES = ["read", "write"] as const;
export type TokenScope = (typeof TOKEN_SCOPES)[number];

/** One of the caller's own tokens. Never carries the plaintext or the hash. */
const TokenSummarySchema = v.object({
  id: v.string(),
  label: v.string(),
  created_at: v.string(),
  expires_at: maybe(v.string()),
  last_used_at: maybe(v.string()),
  revoked_at: maybe(v.string()),
  /** What the token may do, always explicit; both is unrestricted. */
  scopes: list(v.picklist(TOKEN_SCOPES)),
  /** The token's agent may store knowledge without asking first. */
  trusted_write: v.optional(v.boolean(), false),
  /** The token's agent may send requests with my secrets through TK. */
  use_secrets: v.optional(v.boolean(), false),
});
export type TokenSummary = v.InferOutput<typeof TokenSummarySchema>;

/** The one-time creation answer: carries the plaintext, shown exactly once. */
const TokenCreatedSchema = v.object({ ...TokenSummarySchema.entries, token: v.string() });
export type TokenCreated = v.InferOutput<typeof TokenCreatedSchema>;

const id = encodeURIComponent;

/**
 * Personal access tokens: how an AI agent authenticates as the person. Self-service for every
 * signed-in person, who manages only their own (internal/httpapi/tokens.go).
 */
@Injectable({ providedIn: "root" })
export class TokensApi {
  private readonly api = inject(Api);

  async list(): Promise<TokenSummary[]> {
    const body = await this.api.get(
      "/api/v1/tokens",
      v.object({ tokens: list(TokenSummarySchema) }),
      "could not load the tokens",
    );
    return body.tokens;
  }

  /** `scopes` is only sent by admin/supervisor; left out the token is unrestricted. */
  create(
    label: string,
    expiresInDays: number | null,
    scopes?: readonly TokenScope[],
    trustedWrite = false,
    useSecrets = false,
  ): Promise<TokenCreated> {
    return this.api.post(
      "/api/v1/tokens",
      {
        label,
        expires_in_days: expiresInDays ?? 0,
        ...(scopes === undefined ? {} : { scopes }),
        ...(trustedWrite ? { trusted_write: true } : {}),
        ...(useSecrets ? { use_secrets: true } : {}),
      },
      TokenCreatedSchema,
      "could not create the token",
    );
  }

  /** Change what one of my active tokens may do (admin/supervisor only). */
  updateScopes(tokenId: string, scopes: readonly TokenScope[]): Promise<TokenSummary> {
    return this.api.patch(
      `/api/v1/tokens/${id(tokenId)}`,
      { scopes },
      TokenSummarySchema,
      "could not change the access",
    );
  }

  /** Let one of my active tokens save without asking, or require asking again. */
  setTrustedWrite(tokenId: string, trustedWrite: boolean): Promise<TokenSummary> {
    return this.api.patch(
      `/api/v1/tokens/${id(tokenId)}`,
      { trusted_write: trustedWrite },
      TokenSummarySchema,
      "could not change the token",
    );
  }

  /** Let one of my active tokens use my secrets, or not. */
  setUseSecrets(tokenId: string, useSecrets: boolean): Promise<TokenSummary> {
    return this.api.patch(
      `/api/v1/tokens/${id(tokenId)}`,
      { use_secrets: useSecrets },
      TokenSummarySchema,
      "could not change the token",
    );
  }

  /** Soft: the token becomes unusable, the row stays in the list. */
  revoke(tokenId: string): Promise<void> {
    return this.api.send(
      "POST",
      `/api/v1/tokens/${id(tokenId)}/revoke`,
      undefined,
      "could not revoke the token",
    );
  }

  /** Hard: the row is gone, whatever its status. */
  delete(tokenId: string): Promise<void> {
    return this.api.send(
      "DELETE",
      `/api/v1/tokens/${id(tokenId)}`,
      undefined,
      "could not delete the token",
    );
  }
}
