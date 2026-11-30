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
  Button,
  Checkbox,
  Choice,
  FormField,
  Input,
  Modal,
  ModalFooter,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import { AdminApi } from "../api";
import { NOTIFICATION_EVENTS, type NotificationEvent, type NotificationsState } from "../schemas";
import { DigestFields, digestHour } from "./digest-fields";
import { EVENT_LABEL } from "./notification-labels";

/** 24 random bytes as URL-safe base64: strong enough that nobody has to invent a signing secret. */
function generateSecret(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(24));
  return btoa(String.fromCharCode(...bytes))
    .replaceAll("+", "-")
    .replaceAll("/", "_")
    .replaceAll("=", "");
}

/** A whole number inside [1, max], or null while the field is empty or not a number. */
function wholeNumber(text: string, max: number): number | null {
  if (!/^\d+$/.test(text.trim())) return null;
  const n = Number(text.trim());
  return n >= 1 && n <= max ? n : null;
}

/**
 * Where messages about problems go. The address (a Slack-style URL is a secret in itself) and the
 * signing secret are write-only: an edit shows them empty, and empty keeps what is stored.
 */
@Component({
  selector: "app-notification-dialog",
  imports: [
    DigestFields,
    Alert,
    Button,
    Checkbox,
    Choice,
    FormField,
    Input,
    Modal,
    ModalFooter,
    TranslatePipe,
  ],
  templateUrl: "./notification-dialog.html",
  styleUrl: "./offsite-dialog.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class NotificationDialog {
  readonly open = model(false);
  /** What the server knows: the stored webhook (never its address), the defaults and limits. */
  readonly state = input.required<NotificationsState>();
  readonly saved = output<void>();

  private readonly api = inject(AdminApi);
  protected readonly i18n = inject(I18n);

  protected readonly url = signal("");
  protected readonly signingSecret = signal("");
  protected readonly removeSecret = signal(false);
  protected readonly events = signal<readonly NotificationEvent[]>([]);
  protected readonly approvalsText = signal("");
  protected readonly expiringText = signal("");
  protected readonly digestWeekday = signal(1);
  protected readonly digestHourText = signal("8");
  protected readonly enabled = signal(true);
  protected readonly busy = signal(false);
  protected readonly confirmRemove = signal(false);
  protected readonly error = signal<string | null>(null);

  protected readonly allEvents = NOTIFICATION_EVENTS;
  protected readonly eventLabel = EVENT_LABEL;
  protected readonly generate = generateSecret;

  protected readonly stored = computed(() => this.state().webhook);
  protected readonly editing = computed(() => this.stored() !== null);
  private readonly approvals = computed(() =>
    wholeNumber(this.approvalsText(), this.state().limits.max_approvals_after_hours),
  );
  private readonly expiring = computed(() =>
    wholeNumber(this.expiringText(), this.state().limits.max_expiring_within_days),
  );
  protected readonly canSave = computed(
    () =>
      !this.busy() &&
      this.events().length > 0 &&
      (!this.events().includes("approvals") || this.approvals() !== null) &&
      (!this.events().includes("expiring") || this.expiring() !== null) &&
      (!this.events().includes("digest") || digestHour(this.digestHourText()) !== null) &&
      (this.editing() || this.url().trim() !== ""),
  );
  protected readonly urlHint = computed(() => {
    const stored = this.stored();
    return stored === null
      ? this.i18n.t("admin.notifications.urlHint")
      : this.i18n.t("admin.notifications.urlKeep", { target: stored.target });
  });

  constructor() {
    effect(() => {
      if (!this.open()) return;
      const state = this.state();
      untracked(() => {
        const stored = state.webhook;
        this.url.set("");
        this.signingSecret.set("");
        this.removeSecret.set(false);
        this.events.set(stored?.settings.events ?? ["backup", "offsite", "health"]);
        this.approvalsText.set(
          String(stored?.settings.approvals_after_hours ?? state.defaults.approvals_after_hours),
        );
        this.expiringText.set(
          String(stored?.settings.expiring_within_days ?? state.defaults.expiring_within_days),
        );
        this.digestWeekday.set(stored?.settings.digest_weekday ?? 1);
        this.digestHourText.set(String(stored?.settings.digest_hour ?? 8));
        this.enabled.set(stored?.enabled ?? true);
        this.confirmRemove.set(false);
        this.error.set(null);
      });
    });
  }

  protected text(event: Event): string {
    return event.target instanceof HTMLInputElement ? event.target.value : "";
  }

  protected checked(event: Event): boolean {
    return event.target instanceof HTMLInputElement && event.target.checked;
  }

  protected typedSecret(event: Event): void {
    const value = this.text(event);
    this.signingSecret.set(value);
    if (value !== "") this.removeSecret.set(false);
  }

  protected toggle(event: NotificationEvent, on: boolean): void {
    const next = on ? [...this.events(), event] : this.events().filter((e) => e !== event);
    this.events.set(NOTIFICATION_EVENTS.filter((e) => next.includes(e)));
  }

  protected close(open: boolean): void {
    if (!open && !this.busy()) this.open.set(false);
  }

  protected save(): Promise<void> {
    const state = this.state();
    return this.run(() =>
      this.api.saveNotifications({
        url: this.url().trim(),
        signing_secret: this.signingSecret().trim(),
        remove_signing_secret: this.removeSecret(),
        enabled: this.enabled(),
        settings: {
          events: [...this.events()],
          approvals_after_hours: this.approvals() ?? state.defaults.approvals_after_hours,
          expiring_within_days: this.expiring() ?? state.defaults.expiring_within_days,
          digest_weekday: this.digestWeekday(),
          digest_hour: digestHour(this.digestHourText()) ?? 8,
        },
      }),
    );
  }

  protected remove(): Promise<void> {
    return this.run(() => this.api.removeNotifications());
  }

  private async run(action: () => Promise<unknown>): Promise<void> {
    this.busy.set(true);
    this.error.set(null);
    try {
      await action();
      this.saved.emit();
      this.open.set(false);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.busy.set(false);
    }
  }
}
