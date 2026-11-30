import { ChangeDetectionStrategy, Component, inject, signal } from "@angular/core";
import { FormField, Page, Select } from "@odinscode/carbide-ng-core";
import { Session } from "../../../api/session";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import { ActivityPanel } from "./activity-panel";
import { AuditLogPanel } from "./audit-log-panel";
import { BackupsPanel } from "./backups-panel";
import { LatencyPanel } from "./latency-panel";
import { NotificationsPanel } from "./notifications-panel";
import { SearchStatsPanel } from "./search-stats-panel";
import { StoragePanel } from "./storage-panel";

const PERIOD_DAYS = [7, 30, 90, 365] as const;

/**
 * The operator overview, read-only for admin and supervisor: the menu offers it only to
 * them and the backend refuses everyone else. One period selector drives every panel that shows a
 * span of time; the storage panel is a snapshot of now, and the audit log has its own date filter.
 */
@Component({
  selector: "app-dashboard",
  imports: [
    ActivityPanel,
    AuditLogPanel,
    BackupsPanel,
    FormField,
    NotificationsPanel,
    Page,
    SearchStatsPanel,
    Select,
    StoragePanel,
    LatencyPanel,
    TranslatePipe,
  ],
  templateUrl: "./dashboard-page.html",
  styleUrl: "./dashboard-page.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DashboardPage {
  private readonly session = inject(Session);
  private readonly i18n = inject(I18n);

  protected readonly periods = PERIOD_DAYS;
  protected readonly days = signal<number>(30);
  /** Admin only; a supervisor sees the status of the backups and nothing to configure. */
  protected readonly canConfigure = this.session.isAdmin;

  protected periodLabel(days: number): string {
    return this.i18n.t("admin.dashboard.lastDays", { count: days });
  }

  protected pick(event: Event): void {
    if (!(event.target instanceof HTMLSelectElement)) return;
    const chosen = event.target.value;
    const days = PERIOD_DAYS.find((d) => String(d) === chosen);
    if (days !== undefined) this.days.set(days);
  }
}
