import { ChangeDetectionStrategy, Component, computed, inject, model, signal } from "@angular/core";
import {
  Alert,
  Button,
  Choice,
  ChoiceGroup,
  Modal,
  ModalFooter,
  Radio,
} from "@odinscode/carbide-ng-core";
import { Session } from "../api/session";
import { Settings } from "../api/settings";
import { I18n, TranslatePipe } from "../i18n/i18n";
import { LANGUAGE_NAMES, LANGUAGES, type Language } from "../i18n/languages";

/**
 * The interface language for this person: one of the supported languages, or “Default”,
 * which follows the installation's setting. Saved to the account.
 */
@Component({
  selector: "app-language-dialog",
  imports: [Alert, Button, Choice, ChoiceGroup, Modal, ModalFooter, Radio, TranslatePipe],
  template: `
    <cng-modal [(open)]="open" [heading]="'language.title' | t" size="small" [closeLabel]="'display.close' | t">
      <p>{{ "language.hint" | t }}</p>
      @if (error(); as text) {
        <cng-alert status="negative">{{ text }}</cng-alert>
      }
      <fieldset cngChoiceGroup>
        <legend class="visually-hidden">{{ "language.title" | t }}</legend>
        <label cngChoice>
          <input
            type="radio"
            cngRadio
            name="language"
            [checked]="own() === null"
            [disabled]="busy()"
            (change)="choose(null)"
          />
          {{ "language.default" | t: { language: defaultName() } }}
        </label>
        @for (l of languages; track l) {
          <label cngChoice>
            <input
              type="radio"
              cngRadio
              name="language"
              [checked]="own() === l"
              [disabled]="busy()"
              (change)="choose(l)"
            />
            {{ names[l] }}
          </label>
        }
      </fieldset>
      <ng-container cngModalFooter>
        <button cngButton="primary" type="button" (click)="open.set(false)">{{ "display.close" | t }}</button>
      </ng-container>
    </cng-modal>
  `,
  styles: `
    .visually-hidden {
      position: absolute;
      inline-size: 1px;
      block-size: 1px;
      overflow: hidden;
      clip-path: inset(50%);
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class LanguageDialog {
  readonly open = model(false);

  private readonly session = inject(Session);
  private readonly settings = inject(Settings);
  private readonly i18n = inject(I18n);

  protected readonly languages = LANGUAGES;
  protected readonly names = LANGUAGE_NAMES;
  protected readonly busy = signal(false);
  protected readonly error = signal<string | null>(null);

  protected readonly own = computed<Language | null>(() => {
    const language = this.session.profile()?.language;
    return LANGUAGES.find((l) => l === language) ?? null;
  });
  protected readonly defaultName = computed(
    () => LANGUAGE_NAMES[this.settings.value()?.default_language ?? "en"],
  );

  protected async choose(language: Language | null): Promise<void> {
    if (language === this.own() || this.busy()) return;
    this.busy.set(true);
    this.error.set(null);
    try {
      await this.session.setLanguage(language);
    } catch {
      this.error.set(this.i18n.t("language.saveFailed"));
    } finally {
      this.busy.set(false);
    }
  }
}
