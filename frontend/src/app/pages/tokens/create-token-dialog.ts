import {
  ChangeDetectionStrategy,
  Component,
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
import { I18n, TranslatePipe } from "../../i18n/i18n";
import { type TokenCreated, type TokenScope, TokensApi } from "./api";
import { ScopeFields } from "./scope-fields";
import { buildTokenFileContents, fetchCaCertificate, tokenFileName } from "./token-file";

/**
 * Minting a token is two steps: the form, then, once and right here, the plaintext. It is never
 * retrievable again after this closes (only its hash is stored), so the dialog stays open on the
 * result until the person closes it.
 */
@Component({
  selector: "app-create-token-dialog",
  imports: [
    Alert,
    Button,
    Checkbox,
    Choice,
    FormField,
    Input,
    Modal,
    ModalFooter,
    ScopeFields,
    TranslatePipe,
  ],
  templateUrl: "./create-token-dialog.html",
  styleUrl: "./create-token-dialog.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CreateTokenDialog {
  readonly open = model(false);
  /** Admin/supervisor may restrict what the new token can do; everyone else's are unrestricted. */
  readonly canRestrictScopes = input(false);
  /** Fired when the dialog is closed after a token was made: the list has changed. */
  readonly created = output<void>();

  private readonly api = inject(TokensApi);
  protected readonly i18n = inject(I18n);

  protected readonly label = signal("");
  protected readonly expiresInDays = signal<number | null>(null);
  protected readonly scopes = signal<readonly TokenScope[]>(["read", "write"]);
  protected readonly trustedWrite = signal(false);
  protected readonly useSecrets = signal(false);
  protected readonly busy = signal(false);
  protected readonly error = signal<string | null>(null);
  protected readonly result = signal<TokenCreated | null>(null);
  protected readonly copied = signal(false);
  protected readonly fileName = tokenFileName;

  constructor() {
    effect(() => {
      if (!this.open()) return;
      untracked(() => {
        this.label.set("");
        this.expiresInDays.set(null);
        this.scopes.set(["read", "write"]);
        this.trustedWrite.set(false);
        this.useSecrets.set(false);
        this.error.set(null);
        this.result.set(null);
        this.copied.set(false);
      });
    });
  }

  protected typedLabel(event: Event): void {
    if (event.target instanceof HTMLInputElement) this.label.set(event.target.value);
  }

  protected typedDays(event: Event): void {
    if (!(event.target instanceof HTMLInputElement)) return;
    const days = Number.parseInt(event.target.value, 10);
    this.expiresInDays.set(Number.isNaN(days) ? null : days);
  }

  protected toggledTrusted(event: Event): void {
    this.trustedWrite.set(event.target instanceof HTMLInputElement && event.target.checked);
  }

  protected toggledSecrets(event: Event): void {
    this.useSecrets.set(event.target instanceof HTMLInputElement && event.target.checked);
  }

  protected close(open: boolean): void {
    if (open || this.busy()) return;
    this.finish();
  }

  protected finish(): void {
    const made = this.result() !== null;
    this.open.set(false);
    if (made) this.created.emit();
  }

  protected async submit(): Promise<void> {
    this.busy.set(true);
    this.error.set(null);
    try {
      const token = await this.api.create(
        this.label().trim(),
        this.expiresInDays(),
        this.canRestrictScopes() ? this.scopes() : undefined,
        this.trustedWrite(),
        this.useSecrets(),
      );
      this.result.set(token);
      void this.download(token.token);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.busy.set(false);
    }
  }

  /**
   * Hands the plaintext over as a downloaded file, so a person can drop it into their agent
   * instead of copy-pasting a secret through chat: a plain browser download of text built here,
   * plus the proxy's public root certificate when there is one.
   */
  private async download(token: string): Promise<void> {
    const caPem = await fetchCaCertificate();
    const contents = buildTokenFileContents(window.location.origin, token, caPem);
    const url = URL.createObjectURL(new Blob([contents], { type: "text/plain" }));
    const link = document.createElement("a");
    link.href = url;
    link.download = tokenFileName;
    document.body.appendChild(link);
    link.click();
    document.body.removeChild(link);
    URL.revokeObjectURL(url);
  }

  protected async copy(): Promise<void> {
    const token = this.result();
    if (token === null) return;
    try {
      await navigator.clipboard.writeText(token.token);
      this.copied.set(true);
    } catch {
      // The token stays selectable on screen.
    }
  }
}
