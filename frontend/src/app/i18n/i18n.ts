import {
  computed,
  effect,
  Injectable,
  inject,
  Pipe,
  type PipeTransform,
  signal,
} from "@angular/core";
import { ApiError } from "../api/http";
import { formatBytes, formatDuration, formatRelativeTime } from "./format";
import { browserLanguage, DEFAULT_LANGUAGE, isLanguage, type Language } from "./languages";
import {
  isMessageKey,
  LOCALES,
  loadCatalog,
  type MessageKey,
  type Params,
  translate,
} from "./translate";

const STORAGE_KEY = "ks-language";

/** What the last visit chose, so the login page (nobody is known yet) already speaks it. */
function initialLanguage(): Language {
  try {
    const stored = localStorage.getItem(STORAGE_KEY);
    if (isLanguage(stored)) return stored;
  } catch {
    // Blocked storage: fall through to the browser's preference.
  }
  return browserLanguage() ?? DEFAULT_LANGUAGE;
}

function remember(language: Language): void {
  try {
    localStorage.setItem(STORAGE_KEY, language);
  } catch {
    // Best effort: the choice just does not survive a reload.
  }
}

/**
 * The interface language and everything that depends on it: texts from the catalogs, dates,
 * numbers, and the words for a failure. The language is the person's own choice, else the
 * installation's default, else the browser's, else English.
 */
@Injectable({ providedIn: "root" })
export class I18n {
  private readonly current = signal<Language>(initialLanguage());

  readonly language = this.current.asReadonly();
  /** BCP 47 tag handed to `Intl`, e.g. `de-DE`. */
  readonly locale = computed(() => LOCALES[this.current()]);

  constructor() {
    effect(() => {
      document.documentElement.lang = this.current();
    });
  }

  /** Loads the catalog of the language the interface starts in; before the first render. */
  load(): Promise<void> {
    return loadCatalog(this.current());
  }

  /** Switches the interface as soon as its catalog is here, and remembers it for next time. */
  async use(language: Language): Promise<void> {
    await loadCatalog(language);
    remember(language);
    this.current.set(language);
  }

  t(key: MessageKey, params?: Params): string {
    return translate(this.current(), key, params);
  }

  dateTime(value: Date | string | number): string {
    return new Date(value).toLocaleString(this.locale());
  }

  date(value: Date | string | number): string {
    return new Date(value).toLocaleDateString(this.locale());
  }

  number(value: number): string {
    return value.toLocaleString(this.locale());
  }

  relativeTime(iso: string): string {
    return formatRelativeTime(this.locale(), iso);
  }

  bytes(bytes: number): string {
    return formatBytes(this.locale(), bytes);
  }

  duration(ms: number): string {
    return formatDuration(this.locale(), ms);
  }

  /**
   * The words for a failure in the interface language: a server error is translated by its
   * code, a code the catalog does not know (a newer server) and anything else shows its own
   * text, never a bare key.
   */
  error(caught: unknown): string {
    if (caught instanceof ApiError) {
      const key = `error.${caught.code}`;
      return isMessageKey(key) ? this.t(key, caught.params) : caught.message;
    }
    return caught instanceof Error ? caught.message : String(caught);
  }
}

/** `{{ 'login.submit' | t }}`; the compiler checks the key. Re-reads when the language changes. */
@Pipe({ name: "t", pure: false })
export class TranslatePipe implements PipeTransform {
  private readonly i18n = inject(I18n);

  transform(key: MessageKey, params?: Params): string {
    return this.i18n.t(key, params);
  }
}
