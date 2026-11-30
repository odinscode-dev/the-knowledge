import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  inject,
  input,
  model,
  output,
  signal,
  untracked,
} from "@angular/core";
import {
  Alert,
  Badge,
  type BadgeStatus,
  Button,
  Modal,
  ModalFooter,
  Notifications,
  Textarea,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../i18n/i18n";
import type { MessageKey } from "../../i18n/translate";
import { type TaskItem, type TaskListDetail, type TaskState, TasksApi } from "./api";

const STATE_LABEL: Record<TaskState, MessageKey> = {
  open: "tasks.item.open",
  in_progress: "tasks.item.in_progress",
  done: "tasks.item.done",
  needs_input: "tasks.item.needs_input",
  failed: "tasks.item.failed",
};
const STATE_BADGE: Record<TaskState, BadgeStatus> = {
  open: "neutral",
  in_progress: "info",
  done: "positive",
  needs_input: "critical",
  failed: "negative",
};

/** One task list: the questions waiting for the user, the tasks, the log, the report. */
@Component({
  selector: "app-task-list-dialog",
  imports: [Alert, Badge, Button, Modal, ModalFooter, Textarea, TranslatePipe],
  template: `
    <cng-modal
      [open]="open()"
      (openChange)="close($event)"
      [heading]="detail()?.title ?? ''"
      size="large"
      [dismissible]="!busy()"
      [closeLabel]="'common.cancel' | t"
    >
      @if (error(); as text) {
        <cng-alert status="negative">{{ text }}</cng-alert>
      }
      @if (detail(); as d) {
        <div class="body">
          <p class="note">
            {{ "tasks.progress" | t: { done: d.counts.done, total: d.counts.total } }} ·
            {{ (d.status === "open" ? "tasks.status.open" : "tasks.status.closed") | t }}
          </p>

          @if (waiting().length > 0) {
            <section>
              <h3>{{ "tasks.detail.waiting" | t }} ({{ waiting().length }})</h3>
              @for (item of waiting(); track item.id) {
                <div class="question">
                  <strong>{{ label(item) }}</strong>
                  <cng-badge [status]="badge(item)">{{ stateLabel(item) }}</cng-badge>
                  <p>{{ item.note }}</p>
                  @if (d.status === "open") {
                    <textarea
                      cngTextarea
                      rows="2"
                      [attr.aria-label]="'tasks.detail.answer' | t"
                      [disabled]="busy()"
                      [value]="answers()[item.id] ?? ''"
                      (input)="typed(item.id, $event)"
                    ></textarea>
                    <button
                      cngButton="secondary"
                      type="button"
                      [disabled]="busy() || !(answers()[item.id] ?? '').trim()"
                      (click)="answer(item)"
                    >
                      {{ "tasks.detail.answerSend" | t }}
                    </button>
                  }
                </div>
              }
            </section>
          }

          @if (d.instructions) {
            <section>
              <h3>{{ "tasks.detail.instructions" | t }}</h3>
              <p class="pre">{{ d.instructions }}</p>
            </section>
          }
          @if (d.rules) {
            <section>
              <h3>{{ "tasks.detail.rules" | t }}</h3>
              <p class="pre">{{ d.rules }}</p>
            </section>
          }

          <section>
            <h3>{{ "tasks.detail.items" | t }}</h3>
            <ol class="items">
              @for (item of d.items; track item.id) {
                <li>
                  <cng-badge [status]="badge(item)">{{ stateLabel(item) }}</cng-badge>
                  <span>{{ label(item) }}</span>
					@if (item.depends_on.length > 0) {
					  <span class="note">– {{ "tasks.detail.dependsOn" | t }}: {{ item.depends_on.join(", ") }}</span>
					}
					@if (item.criteria.length > 0) {
					  <span class="note">– {{ "tasks.detail.criteria" | t }}: {{ item.criteria.join("; ") }}</span>
					}
					@if (item.checks.length > 0) {
					  <span class="note">– {{ "tasks.detail.checks" | t }}: {{ item.checks.join("; ") }}</span>
					}
                  @if (item.note && item.status === "done") {
                    <span class="note">– {{ item.note }}</span>
                  }
                </li>
              }
            </ol>
          </section>

          @if (d.report) {
            <section>
              <h3>{{ "tasks.detail.report" | t }}</h3>
              <pre class="report">{{ d.report }}</pre>
            </section>
          }

          @if (d.log.length > 0) {
            <section>
              <h3>{{ "tasks.detail.log" | t }}</h3>
              <ul class="log">
                @for (e of d.log; track $index) {
                  <li>
                    <span class="note">{{ i18n.dateTime(e.at) }}</span>
                    {{ e.kind }}{{ e.ref ? " [" + e.ref + "]" : "" }}: {{ e.entry }}
                  </li>
                }
              </ul>
            </section>
          }
        </div>
      }
      <ng-container cngModalFooter>
        @if (detail()?.status === "open") {
          <span class="note hint">{{ "tasks.detail.closeHint" | t }}</span>
          <button cngButton="secondary" type="button" [disabled]="busy()" (click)="closeList()">
            {{ "tasks.detail.close" | t }}
          </button>
        }
        <button cngButton="primary" type="button" [disabled]="busy()" (click)="open.set(false)">
          {{ "common.done" | t }}
        </button>
      </ng-container>
    </cng-modal>
  `,
  styles: `
    .body {
      display: grid;
      gap: var(--cng-space-5);
    }
    section {
      display: grid;
      gap: var(--cng-space-2);
    }
    h3 {
      margin: 0;
      font-size: var(--cng-fs-body);
    }
    .note {
      margin: 0;
      color: var(--cng-text-secondary);
    }
    .hint {
      font-size: var(--cng-fs-small);
      margin-inline-end: auto;
    }
    .pre {
      margin: 0;
      white-space: pre-wrap;
    }
    .question {
      display: grid;
      gap: var(--cng-space-2);
      padding: var(--cng-space-3);
      border: 1px solid var(--cng-border-subtle);
      border-radius: var(--cng-radius-surface);
    }
    .question p {
      margin: 0;
      white-space: pre-wrap;
    }
    .items,
    .log {
      display: grid;
      gap: var(--cng-space-1);
      margin: 0;
      padding-inline-start: var(--cng-space-5);
    }
    .items li {
      display: flex;
      gap: var(--cng-space-2);
      align-items: baseline;
    }
    .log {
      list-style: none;
      padding: 0;
      font-size: var(--cng-fs-small);
    }
    .report {
      margin: 0;
      padding: var(--cng-space-3);
      white-space: pre-wrap;
      font-family: var(--cng-font-mono);
      font-size: var(--cng-fs-small);
      background: var(--cng-layer-2, var(--cng-layer-1));
      border-radius: var(--cng-radius-surface);
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TaskListDialog {
  readonly open = model(false);
  readonly listId = input<string | null>(null);
  readonly changed = output<void>();

  private readonly api = inject(TasksApi);
  private readonly notifications = inject(Notifications);
  protected readonly i18n = inject(I18n);
  protected readonly detail = signal<TaskListDetail | null>(null);
  protected readonly answers = signal<Record<string, string>>({});
  protected readonly busy = signal(false);
  protected readonly error = signal<string | null>(null);

  protected readonly waiting = computed(() =>
    (this.detail()?.items ?? []).filter((i) => i.status === "needs_input" || i.status === "failed"),
  );

  constructor() {
    effect(() => {
      const id = this.listId();
      if (!this.open() || id === null) return;
      untracked(() => {
        this.detail.set(null);
        this.answers.set({});
        this.error.set(null);
        void this.load(id);
      });
    });
  }

  private async load(id: string): Promise<void> {
    try {
      this.detail.set(await this.api.get(id));
    } catch (e) {
      this.error.set(this.i18n.error(e));
    }
  }

  protected label(item: TaskItem): string {
    return item.ref ? `${item.ref} ${item.title}` : item.title;
  }

  protected stateLabel(item: TaskItem): string {
    return this.i18n.t(STATE_LABEL[item.status]);
  }

  protected badge(item: TaskItem): BadgeStatus {
    return STATE_BADGE[item.status];
  }

  protected typed(itemId: string, event: Event): void {
    if (event.target instanceof HTMLTextAreaElement) {
      const value = event.target.value;
      this.answers.update((a) => ({ ...a, [itemId]: value }));
    }
  }

  protected async answer(item: TaskItem): Promise<void> {
    const text = (this.answers()[item.id] ?? "").trim();
    const id = this.listId();
    if (text === "" || id === null) return;
    await this.run(async () => {
      await this.api.answer(item.id, text);
      this.notifications.show({ status: "positive", title: this.i18n.t("tasks.answered") });
      await this.load(id);
    });
  }

  protected async closeList(): Promise<void> {
    const id = this.listId();
    if (id === null) return;
    await this.run(async () => {
      await this.api.close(id);
      await this.load(id);
    });
  }

  private async run(action: () => Promise<void>): Promise<void> {
    this.busy.set(true);
    this.error.set(null);
    try {
      await action();
      this.changed.emit();
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.busy.set(false);
    }
  }

  protected close(open: boolean): void {
    if (!open && !this.busy()) this.open.set(false);
  }
}
