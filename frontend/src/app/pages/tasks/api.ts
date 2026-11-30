import { Injectable, inject } from "@angular/core";
import * as v from "valibot";
import { Api } from "../../api/http";
import { list, maybe } from "../../lib/schemas";

export const TASK_STATES = ["open", "in_progress", "done", "needs_input", "failed"] as const;
export type TaskState = (typeof TASK_STATES)[number];

const countsSchema = v.object({
  open: v.number(),
  in_progress: v.number(),
  done: v.number(),
  needs_input: v.number(),
  failed: v.number(),
  total: v.number(),
});

const summarySchema = v.object({
  id: v.string(),
  title: v.string(),
  status: v.picklist(["open", "closed"]),
  counts: countsSchema,
  created_at: v.string(),
  closed_at: maybe(v.string()),
});
export type TaskListSummary = v.InferOutput<typeof summarySchema>;

const itemSchema = v.object({
  id: v.string(),
  position: v.number(),
  ref: v.optional(v.string(), ""),
  title: v.string(),
  body: v.optional(v.string(), ""),
  depends_on: v.optional(v.array(v.number()), []),
  criteria: v.optional(v.array(v.string()), []),
  checks: v.optional(v.array(v.string()), []),
  status: v.picklist(TASK_STATES),
  note: v.optional(v.string(), ""),
  answer: v.optional(v.string(), ""),
  claimed_by: v.optional(v.string(), ""),
});
export type TaskItem = v.InferOutput<typeof itemSchema>;

const detailSchema = v.object({
  ...summarySchema.entries,
  instructions: v.string(),
  rules: v.string(),
  report: v.optional(v.string(), ""),
  items: list(itemSchema),
  log: v.pipe(
    v.nullable(
      list(
        v.object({
          at: v.string(),
          kind: v.string(),
          ref: v.optional(v.string(), ""),
          entry: v.string(),
        }),
      ),
    ),
    v.transform((l) => l ?? []),
  ),
});
export type TaskListDetail = v.InferOutput<typeof detailSchema>;

const id = encodeURIComponent;

/** Task lists AI agents work through on their own (internal/httpapi/tasks_http.go). */
@Injectable({ providedIn: "root" })
export class TasksApi {
  private readonly api = inject(Api);

  async lists(withClosed: boolean): Promise<TaskListSummary[]> {
    const body = await this.api.get(
      `/api/v1/task-lists${withClosed ? "?closed=1" : ""}`,
      v.object({ lists: list(summarySchema) }),
      "could not load the task lists",
    );
    return body.lists;
  }

  get(listId: string): Promise<TaskListDetail> {
    return this.api.get(
      `/api/v1/task-lists/${id(listId)}`,
      detailSchema,
      "could not load the task list",
    );
  }

  async answer(itemId: string, answer: string): Promise<void> {
    await this.api.post(
      `/api/v1/task-items/${id(itemId)}/answer`,
      { answer },
      v.unknown(),
      "could not save the answer",
    );
  }

  async close(listId: string): Promise<string> {
    const body = await this.api.post(
      `/api/v1/task-lists/${id(listId)}/close`,
      {},
      v.object({ report: v.string() }),
      "could not close the task list",
    );
    return body.report;
  }
}
