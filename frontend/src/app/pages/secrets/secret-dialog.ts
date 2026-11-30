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
  FormField,
  Input,
  Modal,
  ModalFooter,
  Select,
  Textarea,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../i18n/i18n";
import { type Secret, type SecretInput, SecretsApi } from "./api";

/** Store a new secret or change one; the value is write-only and never shown again. */
@Component({
  selector: "app-secret-dialog",
  imports: [Alert, Button, FormField, Input, Modal, ModalFooter, Select, Textarea, TranslatePipe],
  template: `
    <cng-modal
      [open]="open()"
      (openChange)="close($event)"
      [heading]="(secret() ? 'secrets.editTitle' : 'secrets.newTitle') | t"
      size="medium"
      [dismissible]="!busy()"
      [closeLabel]="'common.cancel' | t"
    >
      <div class="form">
        <cng-form-field [label]="'secrets.name' | t" [helper]="'secrets.nameHint' | t">
          <input cngInput [disabled]="busy()" [value]="form().name" (input)="set('name', $event)" />
        </cng-form-field>
        <cng-form-field [label]="'secrets.description' | t">
          <input cngInput [disabled]="busy()" [value]="form().description" (input)="set('description', $event)" />
        </cng-form-field>
        <cng-form-field [label]="'secrets.injectKind' | t">
          <select cngSelect [disabled]="busy()" (change)="set('inject_kind', $event)">
            <option value="header" [selected]="form().inject_kind === 'header'">{{ "secrets.kindHeader" | t }}</option>
            <option value="query" [selected]="form().inject_kind === 'query'">{{ "secrets.kindQuery" | t }}</option>
            <option value="ssh" [selected]="form().inject_kind === 'ssh'">{{ "secrets.kindSsh" | t }}</option>
          </select>
        </cng-form-field>
        @if (ssh()) {
          <cng-form-field
            [label]="'secrets.sshKey' | t"
            [helper]="(secret() ? 'secrets.valueKeepHint' : 'secrets.sshKeyHint') | t"
          >
            <textarea
              cngTextarea
              rows="6"
              autocomplete="off"
              spellcheck="false"
              [disabled]="busy()"
              [value]="form().value"
              (input)="set('value', $event)"
            ></textarea>
          </cng-form-field>
          <cng-form-field [label]="'secrets.sshUser' | t" [helper]="'secrets.sshUserHint' | t">
            <input cngInput [disabled]="busy()" [value]="form().inject_name" (input)="set('inject_name', $event)" />
          </cng-form-field>
        } @else {
          <cng-form-field
            [label]="'secrets.value' | t"
            [helper]="(secret() ? 'secrets.valueKeepHint' : 'secrets.valueHint') | t"
          >
            <input
              cngInput
              type="password"
              autocomplete="off"
              [disabled]="busy()"
              [value]="form().value"
              (input)="set('value', $event)"
            />
          </cng-form-field>
          <cng-form-field [label]="'secrets.injectName' | t" [helper]="'secrets.injectNameHint' | t">
            <input cngInput [disabled]="busy()" [value]="form().inject_name" (input)="set('inject_name', $event)" />
          </cng-form-field>
          <cng-form-field [label]="'secrets.injectFormat' | t" [helper]="'secrets.injectFormatHint' | t">
            <input cngInput [disabled]="busy()" [value]="form().inject_format" (input)="set('inject_format', $event)" />
          </cng-form-field>
        }
        <cng-form-field [label]="'secrets.hosts' | t" [helper]="(ssh() ? 'secrets.sshHostsHint' : 'secrets.hostsHint') | t">
          <input cngInput [disabled]="busy()" [value]="hostsText()" (input)="set('allowed_hosts', $event)" />
        </cng-form-field>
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
export class SecretDialog {
  readonly open = model(false);
  /** The secret to change, or null for a new one. */
  readonly secret = input<Secret | null>(null);
  readonly saved = output<void>();

  private readonly api = inject(SecretsApi);
  private readonly i18n = inject(I18n);
  protected readonly form = signal<SecretInput>(empty());
  protected readonly busy = signal(false);
  protected readonly error = signal<string | null>(null);
  protected readonly hostsText = computed(() => this.form().allowed_hosts.join(", "));
  protected readonly ssh = computed(() => this.form().inject_kind === "ssh");

  constructor() {
    effect(() => {
      if (!this.open()) return;
      const s = this.secret();
      untracked(() => {
        this.error.set(null);
        this.form.set(
          s === null
            ? empty()
            : {
                name: s.name,
                description: s.description,
                value: "",
                inject_kind: s.inject_kind,
                inject_name: s.inject_name,
                inject_format: s.inject_format,
                allowed_hosts: [...s.allowed_hosts],
              },
        );
      });
    });
  }

  protected set(field: keyof SecretInput, event: Event): void {
    const target = event.target;
    if (
      !(
        target instanceof HTMLInputElement ||
        target instanceof HTMLSelectElement ||
        target instanceof HTMLTextAreaElement
      )
    )
      return;
    const value = target.value;
    this.form.update((f) => {
      if (field === "allowed_hosts") {
        return { ...f, allowed_hosts: value.split(/[,\s]+/).filter((h) => h !== "") };
      }
      if (field === "inject_kind") {
        const kind = value === "query" || value === "ssh" ? value : "header";
        // Switching to SSH: the name field becomes the login user, and back again.
        if (kind === "ssh" && f.inject_kind !== "ssh")
          return { ...f, inject_kind: kind, inject_name: "" };
        if (kind !== "ssh" && f.inject_kind === "ssh")
          return { ...f, inject_kind: kind, inject_name: "Authorization" };
        return { ...f, inject_kind: kind };
      }
      return { ...f, [field]: value };
    });
  }

  protected close(open: boolean): void {
    if (!open && !this.busy()) this.open.set(false);
  }

  protected async save(): Promise<void> {
    this.busy.set(true);
    this.error.set(null);
    try {
      const s = this.secret();
      if (s === null) await this.api.create(this.form());
      else await this.api.update(s.id, this.form());
      this.saved.emit();
      this.open.set(false);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.busy.set(false);
    }
  }
}

function empty(): SecretInput {
  return {
    name: "",
    description: "",
    value: "",
    inject_kind: "header",
    inject_name: "Authorization",
    inject_format: "Bearer {secret}",
    allowed_hosts: [],
  };
}
