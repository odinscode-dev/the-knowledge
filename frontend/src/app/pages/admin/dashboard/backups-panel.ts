import {
  ChangeDetectionStrategy,
  Component,
  computed,
  DestroyRef,
  effect,
  inject,
  input,
  signal,
  untracked,
} from "@angular/core";
import {
  Alert,
  Badge,
  Button,
  DataGrid,
  type DataGridColumn,
  KeyFigure,
  KeyFigures,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import { AdminApi } from "../api";
import type { BackupOverview, BackupTarget } from "../schemas";
import {
  DRILL_BADGE,
  DRILL_LABEL,
  DRILL_NOTE,
  HEALTH_BADGE,
  HEALTH_HINT,
  HEALTH_LABEL,
  OFFSITE_BADGE,
  OFFSITE_LABEL,
  SCHEDULE_SOURCE,
} from "./backup-labels";
import { OffsiteDialog } from "./offsite-dialog";
import { ScheduleDialog } from "./schedule-dialog";

type SetRow = BackupOverview["sets"][number];

/** While a copy is requested or the settings were just saved the container answers within a poll or two. */
const REFRESH_WHILE_WAITING_MS = 4000;

/**
 * Whether backups are running and what exists, and whether they are copied off this server. The
 * state comes from the backup container's own status file, read through the backend; each backup
 * was verified (checksums, readable dumps) before it appears here. An admin sets up the off-site
 * copy here; the backup container carries it out. A supervisor sees the status only.
 */
@Component({
  selector: "app-backups-panel",
  imports: [
    Alert,
    Badge,
    Button,
    DataGrid,
    KeyFigure,
    KeyFigures,
    OffsiteDialog,
    ScheduleDialog,
    TranslatePipe,
  ],
  templateUrl: "./backups-panel.html",
  styleUrl: "./panel.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class BackupsPanel {
  readonly canConfigure = input(false);

  private readonly api = inject(AdminApi);
  protected readonly i18n = inject(I18n);

  protected readonly overview = signal<BackupOverview | null>(null);
  protected readonly error = signal<string | null>(null);
  protected readonly target = signal<BackupTarget | null>(null);
  protected readonly offsiteOpen = signal(false);
  protected readonly scheduleOpen = signal(false);
  protected readonly copying = signal(false);
  private readonly copyStarted = signal<number | null>(null);

  protected readonly healthBadge = HEALTH_BADGE;
  protected readonly healthLabel = HEALTH_LABEL;
  protected readonly offsiteBadge = OFFSITE_BADGE;
  protected readonly offsiteLabel = OFFSITE_LABEL;
  protected readonly drillBadge = DRILL_BADGE;
  protected readonly drillLabel = DRILL_LABEL;
  protected readonly drillNote = DRILL_NOTE;
  protected readonly scheduleSource = SCHEDULE_SOURCE;
  protected readonly rowId = (s: SetRow): string => s.name;

  protected readonly hint = computed(() => {
    const o = this.overview();
    if (o === null || o.health === "ok") return "";
    if (o.health === "failed")
      return o.status?.message ?? this.i18n.t("admin.backups.failedDefault");
    return this.i18n.t(HEALTH_HINT[o.health]);
  });

  /** A "copy now" is over once the container recorded an attempt after we asked. */
  protected readonly waiting = computed(() => {
    const o = this.overview();
    const started = this.copyStarted();
    const attempt = o?.offsite.last_attempt_at;
    return (
      o?.offsite.state === "pending" ||
      (started !== null && (attempt === undefined || Date.parse(attempt) < started))
    );
  });

  protected readonly columns = computed<readonly DataGridColumn<SetRow>[]>(() => {
    this.i18n.language();
    return [
      {
        id: "created",
        header: this.i18n.t("admin.backups.column.backup"),
        value: (s) => this.when(s.created_at),
        sortable: false,
      },
      {
        id: "size",
        header: this.i18n.t("admin.backups.column.size"),
        value: (s) => this.i18n.bytes(s.size_bytes),
        sortable: false,
        width: "8rem",
      },
      {
        id: "contents",
        header: this.i18n.t("admin.backups.column.contains"),
        value: (s) => this.contents(s),
        sortable: false,
      },
    ];
  });

  constructor() {
    void this.load();
    effect((onCleanup) => {
      if (!this.waiting()) {
        untracked(() => {
          if (this.copyStarted() !== null) this.copyStarted.set(null);
        });
        return;
      }
      const timer = setInterval(() => void this.load(), REFRESH_WHILE_WAITING_MS);
      onCleanup(() => clearInterval(timer));
    });
    inject(DestroyRef).onDestroy(() => this.copyStarted.set(null));
  }

  protected when(iso?: string): string {
    return iso === undefined ? "—" : this.i18n.dateTime(iso);
  }

  protected latestTook(o: BackupOverview): string {
    const status = o.status;
    return status?.ok === true ? this.seconds(status.duration_ms) : "—";
  }

  protected seconds(ms: number): string {
    return this.i18n.t("admin.backups.seconds", { seconds: Math.max(Math.round(ms / 1000), 1) });
  }

  private contents(s: SetRow): string {
    return [
      this.i18n.t("admin.backups.contents.database"),
      s.has_graph ? this.i18n.t("admin.backups.contents.graph") : null,
      s.has_files ? this.i18n.t("admin.backups.contents.files") : null,
    ]
      .filter((part) => part !== null)
      .join(", ");
  }

  protected async load(): Promise<void> {
    try {
      this.overview.set(await this.api.backups());
      this.error.set(null);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    }
  }

  protected async openOffsite(): Promise<void> {
    this.error.set(null);
    try {
      this.target.set((await this.api.backupTarget()).target);
      this.offsiteOpen.set(true);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    }
  }

  protected async copyNow(): Promise<void> {
    this.copying.set(true);
    this.error.set(null);
    try {
      await this.api.requestOffsiteCopy();
      this.copyStarted.set(Date.now());
      await this.load();
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.copying.set(false);
    }
  }

  /** The container rewrites the schedule within one poll; look again after it did. */
  protected scheduleSaved(): void {
    void this.load();
    setTimeout(() => void this.load(), REFRESH_WHILE_WAITING_MS);
  }
}
