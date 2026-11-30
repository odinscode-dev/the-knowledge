import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  inject,
  signal,
  untracked,
} from "@angular/core";
import {
  Alert,
  Badge,
  Button,
  DataGrid,
  DataGridCellTemplate,
  type DataGridColumn,
  FormField,
  Input,
  Select,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import { isMessageKey } from "../../../i18n/translate";
import { isOneOf } from "../../../lib/guards";
import { AdminApi, type AuditFilters } from "../api";
import { ROLE_LABELS, roleBadge, USER_ROLES } from "../roles";
import type { AuditEvent } from "../schemas";
import { validityDetailText } from "../validityDetail";
import { AuditChangeDialog } from "./audit-change-dialog";
import {
  ACTION_LABEL,
  AUDIT_ACTIONS,
  AUDIT_ORIGINS,
  AUDIT_TARGETS,
  VIEWABLE_ACTIONS,
} from "./audit-labels";
import { MarkedText } from "./marked-text";

const EMPTY_FILTERS: AuditFilters = {
  targetType: "",
  action: "",
  actor: "",
  query: "",
  channel: "",
  since: "",
  until: "",
};

const NAME_KEYS = ["title", "name", "filename"];

/**
 * Every audited write: who did what to which target, when and through which origin. Narrowed by
 * target, action, person, origin, period and a free text over everything the row recorded.
 * A creation or edit of a document can be opened as the change it made.
 */
@Component({
  selector: "app-audit-log-panel",
  imports: [
    Alert,
    AuditChangeDialog,
    Badge,
    Button,
    DataGrid,
    DataGridCellTemplate,
    FormField,
    Input,
    MarkedText,
    Select,
    TranslatePipe,
  ],
  templateUrl: "./audit-log-panel.html",
  styleUrl: "./panel.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AuditLogPanel {
  private readonly api = inject(AdminApi);
  protected readonly i18n = inject(I18n);

  protected readonly filters = signal<AuditFilters>(EMPTY_FILTERS);
  protected readonly events = signal<readonly AuditEvent[]>([]);
  protected readonly cursor = signal<string | undefined>(undefined);
  protected readonly loading = signal(true);
  protected readonly error = signal<string | null>(null);
  protected readonly viewing = signal<AuditEvent | null>(null);
  protected readonly viewOpen = signal(false);

  protected readonly targets = AUDIT_TARGETS;
  protected readonly origins = AUDIT_ORIGINS;
  protected readonly actions = AUDIT_ACTIONS;
  protected readonly actionLabel = ACTION_LABEL;
  protected readonly legend = USER_ROLES;
  protected readonly roleLabel = ROLE_LABELS;
  protected readonly badge = roleBadge;
  protected readonly rowId = (e: AuditEvent): string => e.id;

  protected readonly query = computed(() => this.filters().query);

  protected readonly columns = computed<readonly DataGridColumn<AuditEvent>[]>(() => {
    this.i18n.language();
    return [
      {
        id: "time",
        header: this.i18n.t("admin.audit.when"),
        value: (e) => this.i18n.dateTime(e.occurred_at),
        sortable: false,
        width: "13rem",
      },
      {
        id: "actor",
        header: this.i18n.t("admin.audit.who"),
        value: (e) => this.whoText(e),
        sortable: false,
        width: "20rem",
      },
      {
        id: "what",
        header: this.i18n.t("admin.audit.what"),
        value: (e) => this.whatText(e),
        sortable: false,
        width: "18rem",
      },
      {
        id: "target",
        header: this.i18n.t("admin.audit.target"),
        value: (e) => this.targetName(e),
        sortable: false,
      },
      {
        id: "detail",
        header: this.i18n.t("admin.audit.details"),
        value: (e) => this.detailOf(e),
        sortable: false,
      },
      { id: "change", header: "", value: () => "", sortable: false, width: "10rem" },
    ];
  });

  constructor() {
    // A changed filter starts over from the newest event; the short delay keeps typing in the
    // actor field from firing a request per key.
    effect((onCleanup) => {
      const filters = this.filters();
      let cancelled = false;
      untracked(() => this.loading.set(true));
      const timer = setTimeout(() => {
        this.api
          .audit(filters)
          .then((page) => {
            if (cancelled) return;
            this.events.set(page.events);
            this.cursor.set(page.next_cursor);
            this.error.set(null);
          })
          .catch((e: unknown) => {
            if (!cancelled) this.error.set(this.i18n.error(e));
          })
          .finally(() => {
            if (!cancelled) this.loading.set(false);
          });
      }, 250);
      onCleanup(() => {
        cancelled = true;
        clearTimeout(timer);
      });
    });
  }

  protected set(key: keyof AuditFilters, event: Event): void {
    const t = event.target;
    if (t instanceof HTMLInputElement || t instanceof HTMLSelectElement) {
      this.filters.update((f) => ({ ...f, [key]: t.value }));
    }
  }

  /** The words for the role of the person behind an event, when it is one of the four. */
  protected roleText(role: string): string {
    return isOneOf(USER_ROLES, role) ? this.i18n.t(ROLE_LABELS[role]) : role;
  }

  protected hasViewableChange(e: AuditEvent): boolean {
    return e.target_type === "document" && VIEWABLE_ACTIONS.includes(e.action);
  }

  /** What the event was about, as it was named at the time (the row's own snapshot). */
  protected targetName(e: AuditEvent): string {
    for (const key of NAME_KEYS) {
      const value = e.detail[key];
      if (typeof value === "string" && value !== "") return value;
    }
    return e.target_id;
  }

  /**
   * Where the write came from, in words: "Web" for a person in the interface, "API · <token name>"
   * for an agent on that token (the name is the snapshot the row kept). Empty for rows from before
   * the origin was recorded.
   */
  protected originText(e: AuditEvent): string {
    switch (e.channel) {
      case "web":
        return this.i18n.t("admin.audit.web");
      case "api":
        return this.i18n.t("admin.audit.apiOrigin", {
          label: e.token_label || this.i18n.t("admin.tokens.noLabel"),
        });
      default:
        return "";
    }
  }

  protected whoText(e: AuditEvent): string {
    if (e.channel === "system") return this.i18n.t("admin.audit.system");
    const origin = this.originText(e);
    const name = e.actor_name || "—";
    return origin === "" ? name : `${name} ${this.i18n.t("admin.audit.via", { origin })}`;
  }

  protected via(e: AuditEvent): string {
    const origin = this.originText(e);
    return origin === "" ? "" : this.i18n.t("admin.audit.via", { origin });
  }

  /** What was done, as a sentence; an unknown combination falls back to the raw action and type. */
  protected whatText(e: AuditEvent): string {
    const key = `admin.audit.sentence.${e.target_type}.${e.action}`;
    return isMessageKey(key) ? this.i18n.t(key) : `${e.action} (${e.target_type})`;
  }

  /** Everything the row recorded besides the target's name; a validity change reads as what changed. */
  protected detailOf(e: AuditEvent): string {
    if (e.action === "set_validity") {
      const text = validityDetailText(e.detail, {
        valid: this.i18n.t("admin.audit.validity.valid"),
        validFrom: this.i18n.t("admin.audit.validity.from"),
        validUntil: this.i18n.t("admin.audit.validity.until"),
        reason: this.i18n.t("admin.audit.validity.reason"),
        yes: this.i18n.t("admin.audit.validity.yes"),
        no: this.i18n.t("admin.audit.validity.no"),
        none: this.i18n.t("admin.audit.validity.none"),
        date: (iso) => this.i18n.date(iso),
      });
      if (text !== null) return text;
    }
    return Object.entries(e.detail)
      .filter(([key]) => !NAME_KEYS.includes(key))
      .map(([key, value]) => `${key}: ${typeof value === "string" ? value : JSON.stringify(value)}`)
      .join(" · ");
  }

  protected view(e: AuditEvent): void {
    this.viewing.set(e);
    this.viewOpen.set(true);
  }

  protected async loadMore(): Promise<void> {
    const cursor = this.cursor();
    if (cursor === undefined) return;
    this.loading.set(true);
    try {
      const page = await this.api.audit(this.filters(), cursor);
      this.events.update((prev) => [...prev, ...page.events]);
      this.cursor.set(page.next_cursor);
      this.error.set(null);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.loading.set(false);
    }
  }
}
