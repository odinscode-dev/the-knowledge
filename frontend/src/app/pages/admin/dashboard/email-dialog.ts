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
  Select,
  Textarea,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import type { MessageKey } from "../../../i18n/translate";
import { isOneOf } from "../../../lib/guards";
import { AdminApi } from "../api";
import {
  MAIL_SECURITIES,
  type MailSecurity,
  NOTIFICATION_EVENTS,
  type NotificationEvent,
  type NotificationsState,
} from "../schemas";
import { DigestFields, digestHour } from "./digest-fields";
import { EVENT_LABEL } from "./notification-labels";

const SECURITY_LABEL: Record<MailSecurity, MessageKey> = {
  starttls: "admin.notifications.email.security.starttls",
  tls: "admin.notifications.email.security.tls",
  none: "admin.notifications.email.security.none",
};

/** A whole number inside [1, max], or null while the field is empty or not a number. */
function wholeNumber(text: string, max: number): number | null {
  if (!/^\d+$/.test(text.trim())) return null;
  const n = Number(text.trim());
  return n >= 1 && n <= max ? n : null;
}

/**
 * Where e-mails about problems go: an SMTP server and the people who read them. Server, port,
 * sender and recipients are not secret and come back when the channel is edited; the password is
 * sealed and never does (an empty field keeps it). A password is not sent without encryption,
 * so choosing "no encryption" and a password together is refused by the server.
 */
@Component({
  selector: "app-email-dialog",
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
    Select,
    Textarea,
    TranslatePipe,
  ],
  templateUrl: "./email-dialog.html",
  styleUrl: "./offsite-dialog.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class EmailDialog {
  readonly open = model(false);
  /** What the server knows: the stored channel (never its password), the defaults and limits. */
  readonly state = input.required<NotificationsState>();
  readonly saved = output<void>();

  private readonly api = inject(AdminApi);
  protected readonly i18n = inject(I18n);

  protected readonly host = signal("");
  protected readonly port = signal("");
  protected readonly security = signal<MailSecurity>("starttls");
  protected readonly username = signal("");
  protected readonly password = signal("");
  protected readonly removePassword = signal(false);
  protected readonly from = signal("");
  protected readonly recipients = signal("");
  protected readonly events = signal<readonly NotificationEvent[]>([]);
  protected readonly approvalsText = signal("");
  protected readonly expiringText = signal("");
  protected readonly digestWeekday = signal(1);
  protected readonly digestHourText = signal("8");
  protected readonly enabled = signal(true);
  protected readonly busy = signal(false);
  protected readonly confirmRemove = signal(false);
  protected readonly error = signal<string | null>(null);

  protected readonly securities = MAIL_SECURITIES;
  protected readonly securityLabel = SECURITY_LABEL;
  protected readonly allEvents = NOTIFICATION_EVENTS;
  protected readonly eventLabel = EVENT_LABEL;

  protected readonly stored = computed(() => this.state().email);
  protected readonly editing = computed(() => this.stored() !== null);
  private readonly approvals = computed(() =>
    wholeNumber(this.approvalsText(), this.state().limits.max_approvals_after_hours),
  );
  private readonly expiring = computed(() =>
    wholeNumber(this.expiringText(), this.state().limits.max_expiring_within_days),
  );
  protected readonly addresses = computed(() =>
    this.recipients()
      .split(/[\n,;]+/)
      .map((a) => a.trim())
      .filter((a) => a !== ""),
  );
  protected readonly canSave = computed(
    () =>
      !this.busy() &&
      this.host().trim() !== "" &&
      this.from().trim() !== "" &&
      this.addresses().length > 0 &&
      this.events().length > 0 &&
      (!this.events().includes("approvals") || this.approvals() !== null) &&
      (!this.events().includes("expiring") || this.expiring() !== null) &&
      (!this.events().includes("digest") || digestHour(this.digestHourText()) !== null),
  );

  constructor() {
    effect(() => {
      if (!this.open()) return;
      const state = this.state();
      untracked(() => {
        const stored = state.email;
        this.host.set(stored?.host ?? "");
        this.port.set(stored === null ? "" : String(stored.port));
        this.security.set(stored?.security ?? "starttls");
        this.username.set(stored?.username ?? "");
        this.password.set("");
        this.removePassword.set(false);
        this.from.set(stored?.from ?? "");
        this.recipients.set((stored?.to ?? []).join("\n"));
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
    const t = event.target;
    return t instanceof HTMLInputElement || t instanceof HTMLTextAreaElement ? t.value : "";
  }

  protected checked(event: Event): boolean {
    return event.target instanceof HTMLInputElement && event.target.checked;
  }

  protected pickSecurity(event: Event): void {
    if (event.target instanceof HTMLSelectElement && isOneOf(MAIL_SECURITIES, event.target.value)) {
      this.security.set(event.target.value);
    }
  }

  protected typedPassword(event: Event): void {
    const value = this.text(event);
    this.password.set(value);
    if (value !== "") this.removePassword.set(false);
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
    const port = Number.parseInt(this.port(), 10);
    return this.run(() =>
      this.api.saveEmail({
        host: this.host().trim(),
        // Empty or not a number: the server takes the usual port of the connection chosen.
        port: Number.isNaN(port) ? 0 : port,
        security: this.security(),
        username: this.username().trim(),
        password: this.password(),
        remove_password: this.removePassword(),
        from: this.from().trim(),
        to: this.addresses(),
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
    return this.run(() => this.api.removeEmail());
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
