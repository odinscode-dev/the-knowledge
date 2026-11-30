import { ChangeDetectionStrategy, Component, computed, inject, signal } from "@angular/core";
import {
  Alert,
  KeyFigure,
  KeyFigures,
  Meter,
  ShareBar,
  type SharePart,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import { AdminApi } from "../api";
import type { SystemOverview } from "../schemas";

/** Above this share of the disk the meter turns to alarm. */
const DISK_ALARM_RATIO = 0.9;

/**
 * What fills the disk: the database, the stored files, everything else on it, and what is left.
 * A snapshot of now; the period selector does not apply.
 */
@Component({
  selector: "app-storage-panel",
  imports: [Alert, KeyFigure, KeyFigures, Meter, ShareBar, TranslatePipe],
  template: `
    <section class="panel">
      <h2>{{ "admin.storage.title" | t }}</h2>
      @if (error(); as text) {
        <cng-alert status="negative">{{ text }}</cng-alert>
      }
      @if (overview() === null && error() === null) {
        <p class="note">{{ "common.loading" | t }}</p>
      }
      @if (overview(); as o) {
        @if (o.disk; as disk) {
          <cng-meter
            [label]="'admin.storage.disk' | t"
            [value]="disk.used_bytes"
            [min]="0"
            [max]="disk.total_bytes"
            [color]="diskColor()"
            [valueText]="diskText()"
          />
          <p class="note">{{ diskText() }}</p>
          <cng-share-bar [parts]="parts()" [highlight]="null" [locale]="i18n.locale()" />
          <ul class="legend">
            @for (part of parts(); track part.label) {
              <li><span class="swatch" [style.background]="part.color"></span>{{ part.label }}</li>
            }
          </ul>
        } @else {
          <p class="note">{{ "admin.storage.diskUnavailable" | t }}</p>
        }
        <cng-key-figures [columns]="2">
          <cng-key-figure
            [label]="'admin.storage.database' | t"
            [value]="o.database ? i18n.bytes(o.database.size_bytes) : ('admin.storage.unavailable' | t)"
          />
          <cng-key-figure
            [label]="'admin.storage.storedFiles' | t"
            [value]="filesText()"
          />
        </cng-key-figures>
      }
    </section>
  `,
  styleUrl: "./panel.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class StoragePanel {
  private readonly api = inject(AdminApi);
  protected readonly i18n = inject(I18n);
  protected readonly overview = signal<SystemOverview | null>(null);
  protected readonly error = signal<string | null>(null);

  protected readonly diskColor = computed(() => {
    const disk = this.overview()?.disk;
    return disk != null && disk.used_bytes / disk.total_bytes >= DISK_ALARM_RATIO
      ? "var(--cng-red-600)"
      : "var(--cng-green-600)";
  });

  protected readonly diskText = computed(() => {
    const disk = this.overview()?.disk;
    return disk == null
      ? ""
      : this.i18n.t("admin.storage.diskHelper", {
          used: this.i18n.bytes(disk.used_bytes),
          total: this.i18n.bytes(disk.total_bytes),
          available: this.i18n.bytes(disk.available_bytes),
        });
  });

  protected readonly parts = computed<readonly SharePart[]>(() => {
    const o = this.overview();
    const disk = o?.disk;
    if (o == null || disk == null) return [];
    const db = o.database?.size_bytes ?? 0;
    const files = o.storage?.size_bytes ?? 0;
    const other = Math.max(disk.used_bytes - db - files, 0);
    const size = (n: number) => this.i18n.bytes(n);
    return [
      {
        label: this.i18n.t("admin.storage.legend.database", { size: size(db) }),
        value: db,
        color: "var(--cng-blue-600)",
      },
      {
        label: this.i18n.t("admin.storage.legend.files", { size: size(files) }),
        value: files,
        color: "var(--cng-amber-600)",
      },
      {
        label: this.i18n.t("admin.storage.legend.other", { size: size(other) }),
        value: other,
        color: "var(--cng-grey-600)",
      },
      {
        label: this.i18n.t("admin.storage.legend.free", { size: size(disk.available_bytes) }),
        value: disk.available_bytes,
        color: "var(--cng-green-600)",
      },
    ];
  });

  protected readonly filesText = computed(() => {
    const storage = this.overview()?.storage;
    return storage == null
      ? this.i18n.t("admin.storage.unavailable")
      : this.i18n.t("admin.storage.filesValue", {
          size: this.i18n.bytes(storage.size_bytes),
          files: this.i18n.t("admin.storage.fileCount", { count: storage.file_count }),
        });
  });

  constructor() {
    void this.api
      .systemOverview()
      .then((o) => this.overview.set(o))
      .catch((e: unknown) => this.error.set(this.i18n.error(e)));
  }
}
