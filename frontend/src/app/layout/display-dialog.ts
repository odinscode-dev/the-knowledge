import { ChangeDetectionStrategy, Component, inject, model } from "@angular/core";
import { Button, Choice, ChoiceGroup, Modal, ModalFooter, Radio } from "@odinscode/carbide-ng-core";
import {
  COLOR_SCHEMES,
  type ColorScheme,
  DENSITIES,
  type Density,
} from "@odinscode/carbide-ng-shell";
import { ShellSettings } from "../api/preferences";
import { TranslatePipe } from "../i18n/i18n";
import type { MessageKey } from "../i18n/translate";

const DENSITY_LABELS: Record<Density, MessageKey> = {
  compact: "display.density.compact",
  dense: "display.density.dense",
  large: "display.density.large",
};

const SCHEME_LABELS: Record<ColorScheme, MessageKey> = {
  system: "display.colorScheme.system",
  light: "display.colorScheme.light",
  dark: "display.colorScheme.dark",
};

/** Density and colour scheme. A choice applies at once; there is nothing to confirm. */
@Component({
  selector: "app-display-dialog",
  imports: [Button, Choice, ChoiceGroup, Modal, ModalFooter, Radio, TranslatePipe],
  template: `
    <cng-modal [(open)]="open" [heading]="'display.title' | t" size="small" [closeLabel]="'display.close' | t">
      <fieldset cngChoiceGroup>
        <legend>{{ "display.density" | t }}</legend>
        @for (d of densities; track d) {
          <label cngChoice>
            <input
              type="radio"
              cngRadio
              name="density"
              [value]="d"
              [checked]="shell.value().density === d"
              (change)="setDensity(d)"
            />
            {{ densityLabel(d) | t }}
          </label>
        }
      </fieldset>
      <fieldset cngChoiceGroup>
        <legend>{{ "display.colorScheme" | t }}</legend>
        @for (s of schemes; track s) {
          <label cngChoice>
            <input
              type="radio"
              cngRadio
              name="color-scheme"
              [value]="s"
              [checked]="shell.value().colorScheme === s"
              (change)="setScheme(s)"
            />
            {{ schemeLabel(s) | t }}
          </label>
        }
      </fieldset>
      <ng-container cngModalFooter>
        <button cngButton="primary" type="button" (click)="open.set(false)">{{ "display.close" | t }}</button>
      </ng-container>
    </cng-modal>
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DisplayDialog {
  readonly open = model(false);

  protected readonly shell = inject(ShellSettings);
  protected readonly densities = DENSITIES;
  protected readonly schemes = COLOR_SCHEMES;

  protected densityLabel(density: Density): MessageKey {
    return DENSITY_LABELS[density];
  }

  protected schemeLabel(scheme: ColorScheme): MessageKey {
    return SCHEME_LABELS[scheme];
  }

  protected setDensity(density: Density): void {
    this.shell.change({ ...this.shell.value(), density });
  }

  protected setScheme(colorScheme: ColorScheme): void {
    this.shell.change({ ...this.shell.value(), colorScheme });
  }
}
