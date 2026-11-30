import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  inject,
  model,
  signal,
  untracked,
} from "@angular/core";
import {
  Alert,
  Button,
  Checkbox,
  Choice,
  ChoiceGroup,
  FormField,
  Input,
  Modal,
  ModalFooter,
  Radio,
} from "@odinscode/carbide-ng-core";
import { type AppSettings, Settings } from "../api/settings";
import { I18n, TranslatePipe } from "../i18n/i18n";
import { LANGUAGE_NAMES, LANGUAGES, type Language } from "../i18n/languages";

const MAX_COMPANY_NAME_LENGTH = 120;
/** The backend refuses more (internal/httpapi maxTrashRetentionDays). */
const MAX_TRASH_RETENTION_DAYS = 3650;
/** The backend refuses anything else (internal/httpapi min/maxCuratorIntervalHours). */
const MIN_CURATOR_INTERVAL_HOURS = 1;
const MAX_CURATOR_INTERVAL_HOURS = 168;

/**
 * Admin settings of the installation: the company name in the header, whether a new document
 * needs approval (migration 0009), how long the trash keeps a document, the curator, and the
 * default language. Each change is saved on its own and sends only that field, so changing one
 * never wipes another set a moment earlier.
 */
@Component({
  selector: "app-settings-dialog",
  imports: [
    Alert,
    Button,
    Checkbox,
    Choice,
    ChoiceGroup,
    FormField,
    Input,
    Modal,
    ModalFooter,
    Radio,
    TranslatePipe,
  ],
  templateUrl: "./settings-dialog.html",
  styleUrl: "./settings-dialog.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class SettingsDialog {
  readonly open = model(false);

  private readonly settings = inject(Settings);
  private readonly i18n = inject(I18n);

  protected readonly companyName = signal("");
  protected readonly trashDays = signal("");
  protected readonly curatorHours = signal("");
  protected readonly busy = signal(false);
  protected readonly error = signal<string | null>(null);

  protected readonly current = this.settings.value;
  protected readonly languages = LANGUAGES;
  protected readonly names = LANGUAGE_NAMES;
  protected readonly maxName = MAX_COMPANY_NAME_LENGTH;
  protected readonly maxTrash = MAX_TRASH_RETENTION_DAYS;
  protected readonly minHours = MIN_CURATOR_INTERVAL_HOURS;
  protected readonly maxHours = MAX_CURATOR_INTERVAL_HOURS;

  protected readonly curatorOn = computed(() => this.current()?.curator_enabled ?? true);

  protected readonly trashChanged = computed(() => {
    const saved = this.current()?.trash_retention_days;
    const typed = Number.parseInt(this.trashDays(), 10);
    return !Number.isNaN(typed) && typed !== saved;
  });
  protected readonly hoursChanged = computed(() => {
    const saved = this.current()?.curator_interval_hours;
    const typed = Number.parseInt(this.curatorHours(), 10);
    return !Number.isNaN(typed) && typed !== saved;
  });

  constructor() {
    // Every opening reads what is stored now.
    effect(() => {
      if (!this.open()) return;
      untracked(() => void this.load());
    });
  }

  private async load(): Promise<void> {
    this.error.set(null);
    try {
      this.show(await this.settings.load());
    } catch (e) {
      this.error.set(this.i18n.error(e));
    }
  }

  private show(s: AppSettings): void {
    this.companyName.set(s.company_name);
    this.trashDays.set(String(s.trash_retention_days));
    this.curatorHours.set(String(s.curator_interval_hours));
  }

  protected text(event: Event): string {
    return event.target instanceof HTMLInputElement ? event.target.value : "";
  }

  protected checked(event: Event): boolean {
    return event.target instanceof HTMLInputElement && event.target.checked;
  }

  protected saveCompanyName(): Promise<void> {
    const name = this.companyName().trim();
    if (name === this.current()?.company_name) return Promise.resolve();
    return this.save({ company_name: name });
  }

  protected saveApproval(on: boolean): Promise<void> {
    return this.save({ approval_required: on });
  }

  protected saveTrash(): Promise<void> {
    return this.save({ trash_retention_days: Number.parseInt(this.trashDays(), 10) });
  }

  /** The switch and the interval are two fields of one request to the backend. */
  protected saveCurator(enabled: boolean, hours: string): Promise<void> {
    const interval = Number.parseInt(hours, 10);
    return this.save({
      curator_enabled: enabled,
      curator_interval_hours: Number.isNaN(interval)
        ? (this.current()?.curator_interval_hours ?? 24)
        : interval,
    });
  }

  protected chooseLanguage(language: Language): Promise<void> {
    if (language === this.current()?.default_language) return Promise.resolve();
    return this.save({ default_language: language });
  }

  private async save(change: Partial<AppSettings>): Promise<void> {
    this.busy.set(true);
    this.error.set(null);
    try {
      this.show(await this.settings.patch(change));
    } catch (e) {
      this.error.set(this.i18n.error(e));
      // The stored values come back into the fields.
      const stored = this.settings.value();
      if (stored !== null) this.show(stored);
    } finally {
      this.busy.set(false);
    }
  }
}
