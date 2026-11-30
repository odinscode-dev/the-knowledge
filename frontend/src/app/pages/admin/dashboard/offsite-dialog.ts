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
  Textarea,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import { AdminApi, type BackupTargetInput } from "../api";
import type { BackupTarget, BackupTargetKind, BackupTargetSettings } from "../schemas";

/** 32 random bytes, URL-safe base64: strong enough that nobody has to invent one. */
function generatePassphrase(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(32));
  return btoa(String.fromCharCode(...bytes))
    .replaceAll("+", "-")
    .replaceAll("/", "_")
    .replaceAll("=", "");
}

/**
 * Where backups are copied to off this server. The copies are encrypted in the backup container
 * before they leave, with a passphrase the admin must keep somewhere else too: it cannot be
 * changed later and cannot be recovered. Credentials are write-only: an edit shows them empty,
 * and empty keeps them.
 */
@Component({
  selector: "app-offsite-dialog",
  imports: [
    Alert,
    Button,
    Checkbox,
    Choice,
    FormField,
    Input,
    Modal,
    ModalFooter,
    Textarea,
    TranslatePipe,
  ],
  templateUrl: "./offsite-dialog.html",
  styleUrl: "./offsite-dialog.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class OffsiteDialog {
  readonly open = model(false);
  /** The stored target when editing; null when setting one up. */
  readonly target = input<BackupTarget | null>(null);
  readonly saved = output<void>();

  private readonly api = inject(AdminApi);
  protected readonly i18n = inject(I18n);

  protected readonly kind = signal<BackupTargetKind>("s3");
  protected readonly settings = signal<BackupTargetSettings>({});
  protected readonly accessKey = signal("");
  protected readonly secretKey = signal("");
  protected readonly password = signal("");
  protected readonly privateKey = signal("");
  protected readonly passphrase = signal("");
  protected readonly stored = signal(false);
  protected readonly enabled = signal(true);
  protected readonly busy = signal(false);
  protected readonly confirmRemove = signal(false);
  protected readonly error = signal<string | null>(null);

  protected readonly editing = computed(() => this.target() !== null);
  protected readonly keepHint = computed(() =>
    this.i18n.t(this.editing() ? "admin.offsite.keepHint" : "admin.offsite.required"),
  );
  protected readonly canSave = computed(
    () => !this.busy() && (this.editing() || (this.passphrase().length >= 16 && this.stored())),
  );

  constructor() {
    effect(() => {
      if (!this.open()) return;
      const target = this.target();
      untracked(() => {
        this.kind.set(target?.kind ?? "s3");
        this.settings.set(target?.settings ?? {});
        this.accessKey.set("");
        this.secretKey.set("");
        this.password.set("");
        this.privateKey.set("");
        this.passphrase.set(target === null ? generatePassphrase() : "");
        this.stored.set(false);
        this.enabled.set(target?.enabled ?? true);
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

  protected set(patch: BackupTargetSettings): void {
    this.settings.update((s) => ({ ...s, ...patch }));
  }

  protected setPort(value: string): void {
    const port = Number.parseInt(value, 10);
    const { port: _drop, ...rest } = this.settings();
    this.settings.set(value === "" || Number.isNaN(port) ? rest : { ...rest, port });
  }

  protected close(open: boolean): void {
    if (!open && !this.busy()) this.open.set(false);
  }

  protected save(): Promise<void> {
    const input: BackupTargetInput = {
      kind: this.kind(),
      settings: this.settings(),
      enabled: this.enabled(),
      secrets: {
        access_key: this.accessKey(),
        secret_key: this.secretKey(),
        password: this.password(),
        private_key: this.privateKey(),
        crypt_passphrase: this.editing() ? "" : this.passphrase(),
      },
    };
    return this.run(() => this.api.saveBackupTarget(input));
  }

  protected remove(): Promise<void> {
    return this.run(() => this.api.removeBackupTarget());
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
