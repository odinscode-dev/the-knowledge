import { HttpClient, HttpErrorResponse } from "@angular/common/http";
import { Injectable, inject } from "@angular/core";
import { firstValueFrom } from "rxjs";
import * as v from "valibot";

/** Values a server message is filled with: `{max}` in the text, `{"max": 120}` here. */
export type ErrorParams = Readonly<Record<string, string | number>>;

/** Code for an answer that carried none: a proxy's error page, a failure without a body. */
export const HTTP_ERROR_CODE = "http_error";

/**
 * A failed call. The server sends its English text, a stable code and the values the text
 * needs (backend/internal/httpapi/apierror.go); the interface translates by the code.
 */
export class ApiError extends Error {
  override readonly name = "ApiError";

  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
    readonly params?: ErrorParams,
  ) {
    super(message);
  }
}

const ErrorBody = v.object({
  error: v.optional(v.string()),
  code: v.optional(v.string()),
  params: v.optional(v.record(v.string(), v.union([v.string(), v.number()]))),
});

type Schema<T> = v.GenericSchema<unknown, T>;

/** A body the call sends: JSON for an object, a `FormData` as multipart. */
export type Body = object | undefined;

/**
 * The one way to the server. Every answer is checked against a schema before the rest of the
 * app sees it, so an unexpected answer fails here, with a clear message, instead of later as
 * `undefined is not a function`.
 */
@Injectable({ providedIn: "root" })
export class Api {
  private readonly http = inject(HttpClient);
  private readonly lost = new Set<() => void>();

  /** Called when any call finds the session gone (401 outside the sign-in routes). */
  onSessionLost(listener: () => void): void {
    this.lost.add(listener);
  }

  get<T>(url: string, schema: Schema<T>, failure = "request failed"): Promise<T> {
    return this.call("GET", url, undefined, schema, failure);
  }

  /** `signal` cancels the request; the promise then rejects with an `AbortError`. */
  post<T>(
    url: string,
    body: Body,
    schema: Schema<T>,
    failure = "request failed",
    signal?: AbortSignal,
  ): Promise<T> {
    return this.call("POST", url, body, schema, failure, signal);
  }

  put<T>(url: string, body: Body, schema: Schema<T>, failure = "request failed"): Promise<T> {
    return this.call("PUT", url, body, schema, failure);
  }

  patch<T>(url: string, body: Body, schema: Schema<T>, failure = "request failed"): Promise<T> {
    return this.call("PATCH", url, body, schema, failure);
  }

  /** For calls whose answer, if any, does not matter (204, or the 202 of "copy now"). */
  async send(
    method: "POST" | "PUT" | "PATCH" | "DELETE",
    url: string,
    body?: Body,
    failure = "request failed",
  ): Promise<void> {
    await this.call(method, url, body, v.unknown(), failure);
  }

  /** A file or other binary answer, as a `Blob`. */
  async blob(url: string, failure = "request failed"): Promise<Blob> {
    try {
      return await firstValueFrom(this.http.get(url, { responseType: "blob" }));
    } catch (e) {
      throw this.failure(url, e, failure);
    }
  }

  private async call<T>(
    method: string,
    url: string,
    body: Body,
    schema: Schema<T>,
    failure: string,
    signal?: AbortSignal,
  ): Promise<T> {
    let answer: unknown;
    try {
      answer = await this.request(method, url, body, signal);
    } catch (e) {
      if (e instanceof DOMException && e.name === "AbortError") throw e;
      throw this.failure(url, e, failure);
    }
    const parsed = v.safeParse(schema, answer);
    if (!parsed.success) {
      throw new Error(`Unexpected response from ${url}: ${v.summarize(parsed.issues)}`);
    }
    return parsed.output;
  }

  /** The JSON answer; aborting unsubscribes, which cancels the request in the browser. */
  private request(method: string, url: string, body: Body, signal?: AbortSignal): Promise<unknown> {
    const request$ = this.http.request(method, url, { body, responseType: "json" });
    if (signal === undefined) return firstValueFrom(request$);
    return new Promise((resolve, reject) => {
      const aborted = () => reject(new DOMException("The request was aborted", "AbortError"));
      if (signal.aborted) {
        aborted();
        return;
      }
      const subscription = request$.subscribe({
        next: (value) => resolve(value),
        error: (e: unknown) => {
          signal.removeEventListener("abort", onAbort);
          reject(e);
        },
        complete: () => signal.removeEventListener("abort", onAbort),
      });
      function onAbort(): void {
        subscription.unsubscribe();
        aborted();
      }
      signal.addEventListener("abort", onAbort, { once: true });
    });
  }

  private failure(url: string, e: unknown, failure: string): ApiError {
    if (!(e instanceof HttpErrorResponse)) return new ApiError(0, HTTP_ERROR_CODE, failure);
    const parsed = v.safeParse(ErrorBody, e.error);
    const body = parsed.success ? parsed.output : {};
    const message =
      body.error !== undefined && body.error !== "" ? body.error : `${failure} (${e.status})`;
    // Signing in and asking whether one is signed in answer 401 by design.
    if (e.status === 401 && !url.startsWith("/api/auth/")) {
      for (const listener of this.lost) listener();
    }
    if (body.code !== undefined && body.code !== "") {
      return new ApiError(e.status, body.code, message, body.params);
    }
    return new ApiError(e.status, HTTP_ERROR_CODE, message, { status: e.status });
  }
}
