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
} from "@odinscode/carbide-ng-core";
import { Settings } from "../../../api/settings";
import { I18n, TranslatePipe } from "../../../i18n/i18n";

/** Marks the choice "use the .env value". */
const ENV_CHOICE = "__env__";
const CLOCK = /^([01]\d|2[0-3]):[0-5]\d$/;

/** The IANA zone names the browser knows, UTC first; older browsers get the zone in use and UTC. */
function zoneNames(current: string): string[] {
  const all =
    typeof Intl.supportedValuesOf === "function" ? Intl.supportedValuesOf("timeZone") : [];
  return [...new Set(["UTC", current, ...all])];
}

/**
 * The time of the daily backup. Saved as settings (backup_at, backup_timezone); the backup
 * container takes them over without a restart. Empty values go back to what the .env says.
 */
@Component({
  selector: "app-schedule-dialog",
  imports: [Alert, Button, FormField, Input, Modal, ModalFooter, Select, TranslatePipe],
  template: `
    <cng-modal
      [open]="open()"
      (openChange)="close($event)"
      [heading]="'admin.schedule.modalTitle' | t"
      size="medium"
      [dismissible]="!busy()"
      [closeLabel]="'common.cancel' | t"
    >
      <div class="form">
        <cng-form-field [label]="'admin.schedule.at' | t" [error]="valid() ? null : ('admin.schedule.at' | t)">
          <input cngInput type="time" [disabled]="busy()" [value]="time()" (input)="typedTime($event)" />
        </cng-form-field>
        <cng-form-field [label]="'admin.schedule.timezone' | t">
          <select cngSelect [disabled]="busy()" (change)="pickZone($event)">
            <option [value]="envChoice" [selected]="zone() === envChoice">
              {{ "admin.schedule.useEnv" | t: { value: timezone() } }}
            </option>
            @for (z of zones(); track z) {
              <option [value]="z" [selected]="zone() === z">{{ z }}</option>
            }
          </select>
        </cng-form-field>
        <p class="hint">{{ "admin.schedule.envHint" | t }}</p>
        @if (error(); as text) {
          <cng-alert status="negative">{{ text }}</cng-alert>
        }
      </div>
      <ng-container cngModalFooter>
        @if (fromDashboard()) {
          <button class="reset" cngButton="secondary" type="button" [disabled]="busy()" (click)="save('', '')">
            {{ "admin.schedule.reset" | t }}
          </button>
        }
        <button cngButton="ghost" type="button" [disabled]="busy()" (click)="open.set(false)">
          {{ "common.cancel" | t }}
        </button>
        <button cngButton="primary" type="button" [disabled]="busy() || !valid()" (click)="saveChoice()">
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
    .hint {
      margin: 0;
      color: var(--cng-text-secondary);
      font-size: var(--cng-fs-small);
    }
    .reset {
      margin-inline-end: auto;
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ScheduleDialog {
  readonly open = model(false);
  /** What runs now, and whether it comes from the settings or the .env. */
  readonly at = input.required<string>();
  readonly timezone = input.required<string>();
  readonly fromDashboard = input(false);
  readonly saved = output<void>();

  private readonly settings = inject(Settings);
  private readonly i18n = inject(I18n);
  protected readonly envChoice = ENV_CHOICE;
  protected readonly time = signal("");
  protected readonly zone = signal(ENV_CHOICE);
  protected readonly busy = signal(false);
  protected readonly error = signal<string | null>(null);

  protected readonly zones = computed(() => zoneNames(this.timezone()));
  protected readonly valid = computed(() => CLOCK.test(this.time()));

  constructor() {
    effect(() => {
      if (!this.open()) return;
      const at = this.at();
      const zone = this.fromDashboard() ? this.timezone() : ENV_CHOICE;
      untracked(() => {
        this.time.set(at);
        this.zone.set(zone);
        this.error.set(null);
      });
    });
  }

  protected typedTime(event: Event): void {
    if (event.target instanceof HTMLInputElement) this.time.set(event.target.value);
  }

  protected pickZone(event: Event): void {
    if (event.target instanceof HTMLSelectElement) this.zone.set(event.target.value);
  }

  protected close(open: boolean): void {
    if (!open && !this.busy()) this.open.set(false);
  }

  protected saveChoice(): Promise<void> {
    return this.save(this.time(), this.zone() === ENV_CHOICE ? "" : this.zone());
  }

  protected async save(at: string, zone: string): Promise<void> {
    this.busy.set(true);
    this.error.set(null);
    try {
      await this.settings.patch({ backup_at: at, backup_timezone: zone });
      this.saved.emit();
      this.open.set(false);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.busy.set(false);
    }
  }
}
