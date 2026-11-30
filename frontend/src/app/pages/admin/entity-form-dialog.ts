import {
  ChangeDetectionStrategy,
  Component,
  effect,
  inject,
  input,
  model,
  signal,
  untracked,
} from "@angular/core";
import {
  Alert,
  Button,
  FormField,
  Input,
  Modal,
  ModalFooter,
  Textarea,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../i18n/i18n";
import { entityNameError, MAX_ENTITY_NAME_LENGTH } from "./entity-name";

/**
 * Name and description of a department or a group. The name rules mirror the backend
 * (internal/httpapi/naming.go), so a bad name is caught before the round trip. `submit` does the
 * work; a failure is said inside the dialog, and it closes itself once the work succeeded.
 */
@Component({
  selector: "app-entity-form-dialog",
  imports: [Alert, Button, FormField, Input, Modal, ModalFooter, Textarea, TranslatePipe],
  template: `
    <cng-modal
      [open]="open()"
      (openChange)="close($event)"
      [heading]="heading()"
      size="small"
      [dismissible]="!busy()"
      [closeLabel]="'common.cancel' | t"
    >
      <div class="form">
        <cng-form-field [label]="nameLabel()">
          <input
            cngInput
            [attr.maxlength]="maxLength"
            [placeholder]="namePlaceholder()"
            [disabled]="busy()"
            [value]="name()"
            (input)="typedName($event)"
          />
        </cng-form-field>
        @if (descriptionLabel() !== null) {
          <cng-form-field [label]="descriptionLabel() ?? ''">
            <textarea
              cngTextarea
              rows="3"
              [placeholder]="descriptionPlaceholder()"
              [disabled]="busy()"
              [value]="description()"
              (input)="typedDescription($event)"
            ></textarea>
          </cng-form-field>
        }
        @if (error(); as text) {
          <cng-alert status="negative">{{ text }}</cng-alert>
        }
      </div>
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
  styles: `
    .form {
      display: grid;
      gap: var(--cng-space-4);
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class EntityFormDialog {
  readonly open = model(false);
  readonly heading = input.required<string>();
  readonly nameLabel = input.required<string>();
  readonly namePlaceholder = input("");
  /** Without a description label the dialog has no description field. */
  readonly descriptionLabel = input<string | null>(null);
  readonly descriptionPlaceholder = input("");
  readonly initialName = input("");
  readonly initialDescription = input("");
  readonly submit = input.required<(name: string, description: string) => Promise<void>>();

  private readonly i18n = inject(I18n);
  protected readonly maxLength = MAX_ENTITY_NAME_LENGTH;
  protected readonly name = signal("");
  protected readonly description = signal("");
  protected readonly busy = signal(false);
  protected readonly error = signal<string | null>(null);

  constructor() {
    // Every opening starts from what is given.
    effect(() => {
      if (!this.open()) return;
      const name = this.initialName();
      const description = this.initialDescription();
      untracked(() => {
        this.name.set(name);
        this.description.set(description);
        this.error.set(null);
      });
    });
  }

  protected typedName(event: Event): void {
    if (event.target instanceof HTMLInputElement) this.name.set(event.target.value);
  }

  protected typedDescription(event: Event): void {
    if (event.target instanceof HTMLTextAreaElement) this.description.set(event.target.value);
  }

  protected close(open: boolean): void {
    if (!open && !this.busy()) this.open.set(false);
  }

  protected async save(): Promise<void> {
    const problem = entityNameError((key, params) => this.i18n.t(key, params), this.name());
    if (problem !== null) {
      this.error.set(problem);
      return;
    }
    this.busy.set(true);
    this.error.set(null);
    try {
      await this.submit()(this.name().trim(), this.description().trim());
      this.open.set(false);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.busy.set(false);
    }
  }
}
