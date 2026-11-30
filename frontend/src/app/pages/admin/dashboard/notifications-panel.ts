import { ChangeDetectionStrategy, Component, computed, inject, signal } from "@angular/core";
import {
  Alert,
  Badge,
  type BadgeStatus,
  Button,
  DataGrid,
  DataGridCellTemplate,
  type DataGridColumn,
  KeyFigure,
  KeyFigures,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import { isOneOf } from "../../../lib/guards";
import { AdminApi } from "../api";
import {
  NOTIFICATION_EVENTS,
  type NotificationChannelKind,
  type NotificationEvent,
  type NotificationLogEntry,
  type NotificationsState,
  type NotificationTestResult,
} from "../schemas";
import { EmailDialog } from "./email-dialog";
import { NotificationDialog } from "./notification-dialog";
import {
  CHANNEL_LABEL,
  EVENT_LABEL,
  LOG_STATE_BADGE,
  LOG_STATE_LABEL,
} from "./notification-labels";

const LOG_SHOWN = 10;

/** The state badge of one channel: not set up, on, or set up but switched off. */
function channelBadge(
  i18n: I18n,
  channel: { enabled: boolean } | null,
): { status: BadgeStatus; text: string } {
  if (channel === null)
    return { status: "critical", text: i18n.t("admin.notifications.state.none") };
  return channel.enabled
    ? { status: "positive", text: i18n.t("admin.notifications.state.on") }
    : { status: "neutral", text: i18n.t("admin.notifications.state.off") };
}

/**
 * The channels that hear about problems: a webhook and e-mail. They cover backups, the off-site
 * copy, the services, documents waiting for approval or about to expire. Admin only. The messages
 * are sent by the server in the background, each channel on its own; this panel sets the channels
 * up, sends a test message and lists what went out.
 */
@Component({
  selector: "app-notifications-panel",
  imports: [
    Alert,
    Badge,
    Button,
    DataGrid,
    DataGridCellTemplate,
    KeyFigure,
    KeyFigures,
    EmailDialog,
    NotificationDialog,
    TranslatePipe,
  ],
  templateUrl: "./notifications-panel.html",
  styleUrl: "./panel.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class NotificationsPanel {
  private readonly api = inject(AdminApi);
  protected readonly i18n = inject(I18n);

  protected readonly state = signal<NotificationsState | null>(null);
  protected readonly log = signal<readonly NotificationLogEntry[]>([]);
  protected readonly error = signal<string | null>(null);
  protected readonly editOpen = signal(false);
  protected readonly emailOpen = signal(false);
  protected readonly testing = signal<NotificationChannelKind | null>(null);
  protected readonly testResult = signal<{
    channel: NotificationChannelKind;
    result: NotificationTestResult;
  } | null>(null);

  protected readonly logBadge = LOG_STATE_BADGE;
  protected readonly logLabel = LOG_STATE_LABEL;
  protected readonly rowId = (e: NotificationLogEntry): string =>
    `${e.at}-${e.channel}-${e.event}-${e.state}`;

  protected readonly webhook = computed(() => this.state()?.webhook ?? null);
  protected readonly email = computed(() => this.state()?.email ?? null);
  protected readonly webhookBadge = computed(() => channelBadge(this.i18n, this.webhook()));
  protected readonly emailBadge = computed(() => channelBadge(this.i18n, this.email()));
  protected readonly webhookEvents = computed(() =>
    this.eventsText(this.webhook()?.settings.events),
  );
  protected readonly emailEvents = computed(() => this.eventsText(this.email()?.settings.events));
  protected readonly testText = computed(() => {
    const test = this.testResult();
    if (test === null) return "";
    const { result } = test;
    if (!result.ok)
      return this.i18n.t("admin.notifications.notDelivered", { detail: result.detail ?? "" });
    return test.channel === "email"
      ? this.i18n.t("admin.notifications.email.testOk")
      : this.i18n.t("admin.notifications.testOk", { status: result.status ?? 200 });
  });

  protected readonly columns = computed<readonly DataGridColumn<NotificationLogEntry>[]>(() => {
    this.i18n.language();
    return [
      {
        id: "at",
        header: this.i18n.t("admin.notifications.column.time"),
        value: (e) => this.i18n.dateTime(e.at),
        sortable: false,
        width: "13rem",
      },
      {
        id: "event",
        header: this.i18n.t("admin.notifications.column.event"),
        value: (e) =>
          e.event === "test"
            ? this.i18n.t("admin.notifications.logState.test")
            : this.eventName(e.event),
        sortable: false,
      },
      {
        id: "channel",
        header: this.i18n.t("admin.notifications.column.channel"),
        value: (e) => this.i18n.t(CHANNEL_LABEL[e.channel]),
        sortable: false,
        width: "8rem",
      },
      {
        id: "state",
        header: this.i18n.t("admin.notifications.column.what"),
        value: (e) => this.i18n.t(LOG_STATE_LABEL[e.state]),
        sortable: false,
        width: "10rem",
      },
      {
        id: "result",
        header: this.i18n.t("admin.notifications.column.result"),
        value: (e) =>
          e.ok
            ? this.i18n.t("admin.notifications.delivered")
            : this.i18n.t("admin.notifications.notDelivered", { detail: e.detail ?? "" }),
        sortable: false,
      },
    ];
  });

  constructor() {
    void this.load();
  }

  private eventsText(events: readonly NotificationEvent[] | undefined): string {
    return events?.map((e) => this.i18n.t(EVENT_LABEL[e])).join(", ") || "—";
  }

  private eventName(event: string): string {
    return isOneOf(NOTIFICATION_EVENTS, event) ? this.i18n.t(EVENT_LABEL[event]) : event;
  }

  protected async load(): Promise<void> {
    try {
      const [state, entries] = await Promise.all([
        this.api.notifications(),
        this.api.notificationLog(),
      ]);
      this.state.set(state);
      this.log.set(entries.slice(0, LOG_SHOWN));
      this.error.set(null);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    }
  }

  protected async sendTest(channel: NotificationChannelKind): Promise<void> {
    this.testing.set(channel);
    this.testResult.set(null);
    this.error.set(null);
    try {
      const result =
        channel === "email"
          ? await this.api.sendTestEmail()
          : await this.api.sendTestNotification();
      this.testResult.set({ channel, result });
      await this.load();
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.testing.set(null);
    }
  }

  protected saved(): void {
    this.testResult.set(null);
    void this.load();
  }
}
