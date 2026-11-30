import { ChangeDetectionStrategy, Component, computed, inject, signal } from "@angular/core";
import { Alert, DataGrid, type DataGridColumn } from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import { AdminApi } from "../api";
import type { SystemOverview } from "../schemas";

type LatencyRow = SystemOverview["latency"][number];

/**
 * How long each MCP tool and each step of search and indexing takes: the server's own
 * measurement since its last start, so an admin sees what is slow before guessing.
 */
@Component({
  selector: "app-latency-panel",
  imports: [Alert, DataGrid, TranslatePipe],
  template: `
    <section class="panel">
      <h2>{{ "admin.latency.title" | t }}</h2>
      <p class="note">{{ "admin.latency.note" | t }}</p>
      @if (error(); as text) {
        <cng-alert status="negative">{{ text }}</cng-alert>
      }
      <cng-data-grid
        [label]="'admin.latency.title' | t"
        [columns]="columns()"
        [rows]="rows()"
        [rowId]="rowId"
        [locale]="i18n.locale()"
        [loading]="loading()"
        [loadingText]="'common.loading' | t"
        [emptyText]="'admin.latency.empty' | t"
      />
    </section>
  `,
  styleUrl: "./panel.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class LatencyPanel {
  private readonly api = inject(AdminApi);
  protected readonly i18n = inject(I18n);
  protected readonly rows = signal<readonly LatencyRow[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal<string | null>(null);
  protected readonly rowId = (r: LatencyRow): string => r.name;

  private ms(value: number): string {
    return this.i18n.t("admin.latency.ms", { value: this.i18n.number(Math.round(value)) });
  }

  protected readonly columns = computed<readonly DataGridColumn<LatencyRow>[]>(() => {
    this.i18n.language();
    return [
      { id: "name", header: this.i18n.t("admin.latency.column.name"), value: (r) => r.name },
      {
        id: "count",
        header: this.i18n.t("admin.latency.column.count"),
        value: (r) => this.i18n.number(r.count),
        width: "7rem",
      },
      {
        id: "p50",
        header: this.i18n.t("admin.latency.column.p50"),
        value: (r) => this.ms(r.p50_ms),
        width: "7rem",
      },
      {
        id: "p95",
        header: this.i18n.t("admin.latency.column.p95"),
        value: (r) => this.ms(r.p95_ms),
        width: "7rem",
      },
      {
        id: "max",
        header: this.i18n.t("admin.latency.column.max"),
        value: (r) => this.ms(r.max_ms),
        width: "7rem",
      },
    ];
  });

  constructor() {
    void this.api
      .systemOverview()
      .then((o) => this.rows.set(o.latency))
      .catch((e: unknown) => this.error.set(this.i18n.error(e)))
      .finally(() => this.loading.set(false));
  }
}
