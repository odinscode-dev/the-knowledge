import { ChangeDetectionStrategy, Component, input, output } from "@angular/core";
import { FormField, Input, Select } from "@odinscode/carbide-ng-core";
import { TranslatePipe } from "../../../i18n/i18n";
import type { MessageKey } from "../../../i18n/translate";

const WEEKDAYS: readonly { value: number; label: MessageKey }[] = [
  { value: 1, label: "admin.notifications.weekday.1" },
  { value: 2, label: "admin.notifications.weekday.2" },
  { value: 3, label: "admin.notifications.weekday.3" },
  { value: 4, label: "admin.notifications.weekday.4" },
  { value: 5, label: "admin.notifications.weekday.5" },
  { value: 6, label: "admin.notifications.weekday.6" },
  { value: 7, label: "admin.notifications.weekday.7" },
];

/** When a channel's weekly overview goes out; shared by the webhook and e-mail dialogs. */
@Component({
  selector: "app-digest-fields",
  imports: [FormField, Input, Select, TranslatePipe],
  template: `
    <cng-form-field [label]="'admin.notifications.digestDay' | t">
      <select cngSelect (change)="pickDay($event)">
        @for (d of weekdays; track d.value) {
          <option [value]="d.value" [selected]="weekday() === d.value">{{ d.label | t }}</option>
        }
      </select>
    </cng-form-field>
    <cng-form-field [label]="'admin.notifications.digestHour' | t" [helper]="'admin.notifications.digestHourHint' | t">
      <input cngInput inputmode="numeric" [value]="hourText()" (input)="typedHour($event)" />
    </cng-form-field>
  `,
  styles: `
    :host {
      display: grid;
      gap: var(--cng-space-4);
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DigestFields {
  readonly weekday = input(1);
  readonly hourText = input("8");
  readonly weekdayChange = output<number>();
  readonly hourTextChange = output<string>();
  protected readonly weekdays = WEEKDAYS;

  protected pickDay(event: Event): void {
    if (event.target instanceof HTMLSelectElement)
      this.weekdayChange.emit(Number(event.target.value));
  }

  protected typedHour(event: Event): void {
    if (event.target instanceof HTMLInputElement) this.hourTextChange.emit(event.target.value);
  }
}

/** The hour as typed, or null when it is not a whole number from 0 to 23. */
export function digestHour(text: string): number | null {
  const t = text.trim();
  if (!/^\d{1,2}$/.test(t)) return null;
  const n = Number(t);
  return n <= 23 ? n : null;
}
