import { ChangeDetectionStrategy, Component, computed, inject, signal } from "@angular/core";
import {
  Alert,
  Button,
  Checkbox,
  Choice,
  DataGrid,
  DataGridCellTemplate,
  type DataGridColumn,
  Page,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../i18n/i18n";
import { type TaskListSummary, TasksApi } from "./api";
import { TaskListDialog } from "./task-list-dialog";

/**
 * Task lists AI agents work through on their own: progress at a glance, and the
 * questions agents parked, to answer all at once.
 */
@Component({
  selector: "app-tasks-page",
  imports: [
    Alert,
    Button,
    Checkbox,
    Choice,
    DataGrid,
    DataGridCellTemplate,
    Page,
    TaskListDialog,
    TranslatePipe,
  ],
  template: `
    <cng-page fill [heading]="'tasks.title' | t">
      <p class="note">{{ "tasks.intro" | t }}</p>
      <label cngChoice>
        <input type="checkbox" cngCheckbox [checked]="withClosed()" (change)="toggleClosed($event)" />
        {{ "tasks.showClosed" | t }}
      </label>
      @if (error(); as text) {
        <cng-alert status="negative">{{ text }}</cng-alert>
      }
      <cng-data-grid
        [label]="'tasks.title' | t"
        [columns]="columns()"
        [rows]="lists()"
        [rowId]="rowId"
        [locale]="i18n.locale()"
        [loading]="loading()"
        [loadingText]="'common.loading' | t"
        [emptyText]="'tasks.empty' | t"
      >
        <ng-template cngDataGridCell="actions" [cngDataGridCellOf]="lists()" let-row>
          <button
            cngButton="ghost"
            type="button"
            [attr.aria-label]="'tasks.openNamed' | t: { name: row.title }"
            (click)="show(row)"
          >
            {{ "tasks.open" | t }}
          </button>
        </ng-template>
      </cng-data-grid>
    </cng-page>
    <app-task-list-dialog [(open)]="dialogOpen" [listId]="selected()" (changed)="reload()" />
  `,
  styles: `
    :host {
      display: contents;
    }
    .note {
      margin: 0;
      color: var(--cng-text-secondary);
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TasksPage {
  private readonly api = inject(TasksApi);
  protected readonly i18n = inject(I18n);
  protected readonly lists = signal<readonly TaskListSummary[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal<string | null>(null);
  protected readonly withClosed = signal(false);
  protected readonly selected = signal<string | null>(null);
  protected readonly dialogOpen = signal(false);
  protected readonly rowId = (l: TaskListSummary): string => l.id;

  protected readonly columns = computed<readonly DataGridColumn<TaskListSummary>[]>(() => {
    this.i18n.language();
    return [
      { id: "title", header: this.i18n.t("tasks.column.title"), value: (l) => l.title },
      {
        id: "status",
        header: this.i18n.t("tasks.column.status"),
        value: (l) =>
          this.i18n.t(l.status === "open" ? "tasks.status.open" : "tasks.status.closed"),
        width: "9rem",
      },
      {
        id: "progress",
        header: this.i18n.t("tasks.column.progress"),
        value: (l) => this.i18n.t("tasks.progress", { done: l.counts.done, total: l.counts.total }),
        width: "11rem",
      },
      {
        id: "waiting",
        header: this.i18n.t("tasks.column.waiting"),
        value: (l) => this.i18n.number(l.counts.needs_input + l.counts.failed),
        width: "8rem",
      },
      {
        id: "created",
        header: this.i18n.t("tasks.column.created"),
        value: (l) => this.i18n.dateTime(l.created_at),
        width: "11rem",
      },
      { id: "actions", header: "", value: () => "", sortable: false, width: "7rem" },
    ];
  });

  constructor() {
    void this.reload();
  }

  protected async reload(): Promise<void> {
    this.loading.set(true);
    try {
      this.lists.set(await this.api.lists(this.withClosed()));
      this.error.set(null);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.loading.set(false);
    }
  }

  protected toggleClosed(event: Event): void {
    this.withClosed.set(event.target instanceof HTMLInputElement && event.target.checked);
    void this.reload();
  }

  protected show(list: TaskListSummary): void {
    this.selected.set(list.id);
    this.dialogOpen.set(true);
  }
}
