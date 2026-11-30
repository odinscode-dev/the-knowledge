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
import { Alert, Button, Modal, ModalFooter } from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../i18n/i18n";
import { type TokenScope, type TokenSummary, TokensApi } from "./api";
import { ScopeFields } from "./scope-fields";

/** What one of my own tokens may do (admin/supervisor; the backend enforces it regardless). */
@Component({
  selector: "app-edit-scopes-dialog",
  imports: [Alert, Button, Modal, ModalFooter, ScopeFields, TranslatePipe],
  template: `
    <cng-modal
      [open]="open()"
      (openChange)="close($event)"
      [heading]="heading()"
      size="small"
      [dismissible]="!busy()"
      [closeLabel]="'common.cancel' | t"
    >
      <app-scope-fields [scopes]="scopes()" (scopesChange)="scopes.set($event)" [disabled]="busy()" />
      <p>{{ "admin.tokens.effect" | t }}</p>
      @if (error(); as text) {
        <cng-alert status="negative">{{ text }}</cng-alert>
      }
      <ng-container cngModalFooter>
        <button cngButton="ghost" type="button" [disabled]="busy()" (click)="open.set(false)">
          {{ "common.cancel" | t }}
        </button>
        <button cngButton="primary" type="button" [disabled]="busy()" (click)="save()">
          {{ "common.save" | t }}
        </button>
      </ng-container>
    </cng-modal>
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class EditScopesDialog {
  readonly open = model(false);
  readonly token = input<TokenSummary | null>(null);
  readonly saved = output<void>();

  private readonly api = inject(TokensApi);
  private readonly i18n = inject(I18n);
  protected readonly scopes = signal<readonly TokenScope[]>(["read", "write"]);
  protected readonly busy = signal(false);
  protected readonly error = signal<string | null>(null);

  protected readonly heading = computed(() =>
    this.i18n.t("admin.tokens.accessTitle", {
      label: this.token()?.label || this.i18n.t("admin.tokens.noLabel"),
    }),
  );

  constructor() {
    effect(() => {
      const token = this.token();
      if (!this.open() || token === null) return;
      untracked(() => {
        this.scopes.set(token.scopes);
        this.error.set(null);
      });
    });
  }

  protected close(open: boolean): void {
    if (!open && !this.busy()) this.open.set(false);
  }

  protected async save(): Promise<void> {
    const token = this.token();
    if (token === null) return;
    this.busy.set(true);
    this.error.set(null);
    try {
      await this.api.updateScopes(token.id, this.scopes());
      this.saved.emit();
      this.open.set(false);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.busy.set(false);
    }
  }
}
