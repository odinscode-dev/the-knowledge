import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  inject,
  signal,
  untracked,
} from "@angular/core";
import { RouterLink } from "@angular/router";
import {
  Alert,
  Badge,
  Button,
  DataGrid,
  DataGridCellTemplate,
  type DataGridColumn,
  Notifications,
  Page,
  Select,
  Sparkline,
  type SparkPoint,
} from "@odinscode/carbide-ng-core";
import { Session } from "../../../api/session";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import { isOneOf } from "../../../lib/guards";
import { ConfirmDialog } from "../../../shared/confirm-dialog";
import { AdminApi, type CuratorFilter } from "../api";
import {
  CURATOR_KINDS,
  CURATOR_SEVERITIES,
  type CuratorFinding,
  type CuratorKind,
  type CuratorMute,
  type CuratorReport,
  type CuratorSeverity,
} from "../schemas";
import { CuratorGaps } from "./curator-gaps";
import { KIND_LABELS, SEVERITY_BADGE, SEVERITY_LABELS } from "./labels";
import { MuteDialog } from "./mute-dialog";
import { TwinsDialog } from "./twins-dialog";

/**
 * What the curator found wrong with the corpus, for admin and supervisor:
 * the menu offers the page only to them and only while the curator is switched on, and the
 * backend refuses everyone else. A finding goes away when the document is fixed and the next run
 * no longer finds it; nothing here changes a document. An admin may accept a finding for a while
 * (mute), with a reason the audit log keeps. Below the findings: what is searched without a good
 * answer (knowledge gaps).
 */
@Component({
  selector: "app-curator",
  imports: [
    Alert,
    Badge,
    Button,
    ConfirmDialog,
    CuratorGaps,
    DataGrid,
    DataGridCellTemplate,
    MuteDialog,
    Page,
    RouterLink,
    Select,
    Sparkline,
    TwinsDialog,
    TranslatePipe,
  ],
  templateUrl: "./curator-page.html",
  styleUrl: "./curator.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CuratorPage {
  private readonly api = inject(AdminApi);
  private readonly notifications = inject(Notifications);
  private readonly session = inject(Session);
  protected readonly i18n = inject(I18n);

  protected readonly kind = signal<CuratorKind | undefined>(undefined);
  protected readonly severity = signal<CuratorSeverity | undefined>(undefined);
  protected readonly report = signal<CuratorReport | null>(null);
  protected readonly error = signal<string | null>(null);
  private readonly reloads = signal(0);

  protected readonly muting = signal<CuratorFinding | null>(null);
  protected readonly muteOpen = signal(false);
  protected readonly unmuting = signal<CuratorMute | null>(null);
  protected readonly unmuteOpen = signal(false);
  protected readonly comparing = signal<CuratorFinding | null>(null);
  protected readonly twinsOpen = signal(false);

  protected readonly kinds = CURATOR_KINDS;
  protected readonly severities = CURATOR_SEVERITIES;
  protected readonly severityBadge = SEVERITY_BADGE;

  /** Only an admin mutes a finding or lifts a mute; a supervisor reads. */
  protected readonly canMute = this.session.isAdmin;
  protected readonly findingId = (f: CuratorFinding): string => `${f.kind}:${f.document_id}`;
  protected readonly muteId = (m: CuratorMute): string => `${m.kind}:${m.document_id}`;

  protected readonly filter = computed<CuratorFilter>(() => ({
    kind: this.kind(),
    severity: this.severity(),
  }));
  protected readonly markdownUrl = computed(() =>
    this.api.curatorExportUrl(this.filter(), "markdown"),
  );
  protected readonly jsonUrl = computed(() => this.api.curatorExportUrl(this.filter(), "json"));

  protected readonly findings = computed(() => this.report()?.findings ?? []);
  protected readonly newCount = computed(() => this.findings().filter((f) => f.new).length);
  protected readonly lastRun = computed(() => this.report()?.last_run ?? null);
  protected readonly summary = computed(() => {
    const report = this.report();
    if (report === null) return "";
    const run = report.last_run;
    return run === null
      ? this.i18n.t("curator.neverRun")
      : this.i18n.t("curator.summary", {
          when: this.i18n.dateTime(run.started_at),
          open: this.i18n.t("curator.openCount", { count: report.total }),
        });
  });
  protected readonly hint = computed(() =>
    this.i18n.t("curator.hint", { hours: this.report()?.interval_hours ?? 24 }),
  );

  /** Open findings after each recent run, oldest first. */
  protected readonly trend = computed<readonly SparkPoint[]>(() =>
    (this.report()?.history ?? []).map((p) => ({ time: new Date(p.started_at), value: p.open })),
  );

  protected readonly muteTitle = computed(() => this.titleOf(this.muting()?.title ?? ""));
  protected readonly unmuteMessage = computed(() => {
    const m = this.unmuting();
    return m === null
      ? ""
      : this.i18n.t("curator.unmute.message", {
          kind: this.i18n.t(KIND_LABELS[m.kind]),
          title: this.titleOf(m.title),
        });
  });

  private openCount(kind: CuratorKind): number {
    return this.report()?.counts.find((c) => c.kind === kind)?.open ?? 0;
  }

  protected kindLabel(kind: CuratorKind): string {
    return this.i18n.t("curator.kindCount", {
      kind: this.i18n.t(KIND_LABELS[kind]),
      count: this.openCount(kind),
    });
  }

  protected severityLabel(severity: CuratorSeverity): string {
    return this.i18n.t(SEVERITY_LABELS[severity]);
  }

  protected kindName(kind: CuratorKind): string {
    return this.i18n.t(KIND_LABELS[kind]);
  }

  protected titleOf(title: string): string {
    return title === "" ? this.i18n.t("curator.hiddenDocument") : title;
  }

  private detailText(f: CuratorFinding): string {
    const d = f.detail;
    const t = this.i18n.t.bind(this.i18n);
    switch (f.kind) {
      case "too_large":
        return t("curator.detail.chars", { count: d.chars ?? 0 });
      case "chunks_at_limit":
        return t("curator.detail.atLimit", { part: d.at_limit ?? 0, count: d.chunks ?? 0 });
      case "heading_only":
        return t("curator.detail.headingOnly", { part: d.heading_only ?? 0, count: d.chunks ?? 0 });
      case "torn_intro":
        return t("curator.detail.torn", { part: d.torn ?? 0, count: d.chunks ?? 0 });
      case "expired":
      case "expiring":
        return d.valid_until === undefined
          ? "—"
          : t("curator.detail.validUntil", { date: this.i18n.date(d.valid_until) });
      case "broken_reference":
      case "reference_to_invalid":
        return t("curator.detail.targets", { count: d.count ?? 0 });
      case "malformed_reference":
        return t("curator.detail.names", { names: (d.names ?? []).join(", ") });
      case "duplicate_candidate":
        return t("curator.detail.partners", { count: d.partners?.length ?? 0 });
      case "legacy_reference":
        return t("curator.detail.legacy", { count: d.count ?? 0 });
      case "stale_pending":
      case "stale_rejected":
      case "seed_outdated":
        return d.since === undefined
          ? "—"
          : t("curator.detail.since", { date: this.i18n.date(d.since) });
      default:
        return "—";
    }
  }

  protected readonly findingColumns = computed<readonly DataGridColumn<CuratorFinding>[]>(() => {
    this.i18n.language();
    return [
      {
        id: "severity",
        header: this.i18n.t("curator.col.severity"),
        value: (f) => CURATOR_SEVERITIES.indexOf(f.severity),
        sortable: false,
        width: "8rem",
      },
      {
        id: "kind",
        header: this.i18n.t("curator.col.kind"),
        value: (f) => this.kindName(f.kind),
        sortable: false,
        width: "13rem",
      },
      {
        id: "title",
        header: this.i18n.t("curator.col.document"),
        value: (f) => f.title,
        sortable: false,
      },
      {
        id: "detail",
        header: this.i18n.t("curator.col.detail"),
        value: (f) => this.detailText(f),
        sortable: false,
        width: "12rem",
      },
      {
        id: "firstSeen",
        header: this.i18n.t("curator.col.firstSeen"),
        value: (f) => this.i18n.dateTime(f.first_seen_at),
        sortable: false,
        width: "11rem",
      },
      { id: "actions", header: "", value: () => "", sortable: false, width: "14rem" },
    ];
  });

  protected readonly resolvedColumns = computed<readonly DataGridColumn<CuratorFinding>[]>(() => {
    this.i18n.language();
    return [
      {
        id: "kind",
        header: this.i18n.t("curator.col.kind"),
        value: (f) => this.kindName(f.kind),
        sortable: false,
        width: "16rem",
      },
      {
        id: "title",
        header: this.i18n.t("curator.col.document"),
        value: (f) => f.title,
        sortable: false,
      },
    ];
  });

  protected readonly muteColumns = computed<readonly DataGridColumn<CuratorMute>[]>(() => {
    this.i18n.language();
    return [
      {
        id: "kind",
        header: this.i18n.t("curator.col.kind"),
        value: (m) => this.kindName(m.kind),
        sortable: false,
        width: "16rem",
      },
      {
        id: "title",
        header: this.i18n.t("curator.col.document"),
        value: (m) => m.title,
        sortable: false,
      },
      {
        id: "reason",
        header: this.i18n.t("curator.col.reason"),
        value: (m) => m.reason,
        sortable: false,
      },
      {
        id: "until",
        header: this.i18n.t("curator.col.until"),
        value: (m) => this.i18n.date(m.until),
        sortable: false,
        width: "9rem",
      },
      {
        id: "by",
        header: this.i18n.t("curator.col.mutedBy"),
        value: (m) => m.muted_by_name,
        sortable: false,
        width: "12rem",
      },
      ...(this.canMute()
        ? [{ id: "actions", header: "", value: () => "", sortable: false, width: "10rem" }]
        : []),
    ];
  });

  constructor() {
    effect(() => {
      const filter = this.filter();
      this.reloads();
      untracked(() => void this.load(filter));
    });
  }

  private async load(filter: CuratorFilter): Promise<void> {
    try {
      this.report.set(await this.api.curatorReport(filter));
      this.error.set(null);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    }
  }

  protected reload(): void {
    this.reloads.update((n) => n + 1);
  }

  protected pickKind(event: Event): void {
    if (event.target instanceof HTMLSelectElement) {
      const value = event.target.value;
      this.kind.set(isOneOf(CURATOR_KINDS, value) ? value : undefined);
    }
  }

  protected pickSeverity(event: Event): void {
    if (event.target instanceof HTMLSelectElement) {
      const value = event.target.value;
      this.severity.set(isOneOf(CURATOR_SEVERITIES, value) ? value : undefined);
    }
  }

  protected mute(finding: CuratorFinding): void {
    this.muting.set(finding);
    this.muteOpen.set(true);
  }

  protected compare(finding: CuratorFinding): void {
    this.comparing.set(finding);
    this.twinsOpen.set(true);
  }

  protected askUnmute(mute: CuratorMute): void {
    this.unmuting.set(mute);
    this.unmuteOpen.set(true);
  }

  protected muted(): void {
    this.notifications.show({ status: "positive", title: this.i18n.t("curator.mute.done") });
    this.reload();
  }

  protected readonly unmute = async (): Promise<void> => {
    const m = this.unmuting();
    if (m === null) return;
    await this.api.unmuteFinding(m.kind, m.document_id);
    this.notifications.show({ status: "positive", title: this.i18n.t("curator.unmute.done") });
    this.reload();
  };
}
