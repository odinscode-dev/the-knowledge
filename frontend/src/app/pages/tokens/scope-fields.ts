import { ChangeDetectionStrategy, Component, input, output } from "@angular/core";
import { Checkbox, Choice } from "@odinscode/carbide-ng-core";
import { TranslatePipe } from "../../i18n/i18n";
import type { TokenScope } from "./api";

/**
 * The two access checkboxes shared by the create and edit dialogs. At least one stays on: a token
 * that can do nothing is a mistake, and the backend refuses it too (internal/httpapi/scope.go).
 */
@Component({
  selector: "app-scope-fields",
  imports: [Checkbox, Choice, TranslatePipe],
  template: `
    <label cngChoice>
      <input
        type="checkbox"
        cngCheckbox
        [checked]="has('read')"
        [disabled]="disabled() || (only() && has('read'))"
        (change)="toggle('read', $event)"
      />
      {{ "admin.tokens.scopeRead" | t }}
    </label>
    <label cngChoice>
      <input
        type="checkbox"
        cngCheckbox
        [checked]="has('write')"
        [disabled]="disabled() || (only() && has('write'))"
        (change)="toggle('write', $event)"
      />
      {{ "admin.tokens.scopeWrite" | t }}
    </label>
  `,
  styles: `
    :host {
      display: grid;
      gap: var(--cng-space-2);
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ScopeFields {
  readonly scopes = input.required<readonly TokenScope[]>();
  readonly disabled = input(false);
  readonly scopesChange = output<readonly TokenScope[]>();

  protected has(scope: TokenScope): boolean {
    return this.scopes().includes(scope);
  }

  protected only(): boolean {
    return this.scopes().length === 1;
  }

  protected toggle(scope: TokenScope, event: Event): void {
    const on = event.target instanceof HTMLInputElement && event.target.checked;
    const next = on ? [...this.scopes(), scope] : this.scopes().filter((s) => s !== scope);
    if (next.length > 0) this.scopesChange.emit(next);
  }
}
