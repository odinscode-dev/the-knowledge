import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  inject,
  input,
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
  Select,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import { ConfirmDialog } from "../../../shared/confirm-dialog";
import { AdminApi } from "../api";
import type { CuratorGap, CuratorGapOutcome, CuratorGaps as CuratorGapsReport } from "../schemas";
import { GapDialog } from "./gap-dialog";
import { OUTCOME_BADGE, OUTCOME_LABELS } from "./labels";

const WINDOWS = [7, 30, 90, 365] as const;
const DEFAULT_WINDOW = 30;

/**
 * The knowledge gaps: groups of searches, people's and agents', whose best hits
 * are weak, from the anonymous search log. What a group means, an admin decides; the decision
 * takes it out of the list until it is taken back.
 */
@Component({
  selector: "app-curator-gaps",
  imports: [
    Alert,
    Badge,
    Button,
    ConfirmDialog,
    DataGrid,
    DataGridCellTemplate,
    GapDialog,
    RouterLink,
    Select,
    TranslatePipe,
  ],
  templateUrl: "./curator-gaps.html",
  styleUrl: "./curator.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CuratorGaps {
  /** Only an admin decides; a supervisor reads. */
  readonly canDecide = input(false);

  private readonly api = inject(AdminApi);
  private readonly notifications = inject(Notifications);
  protected readonly i18n = inject(I18n);

  protected readonly windows = WINDOWS;
  protected readonly days = signal<number>(DEFAULT_WINDOW);
  protected readonly report = signal<CuratorGapsReport | null>(null);
  protected readonly error = signal<string | null>(null);
  protected readonly deciding = signal<CuratorGap | null>(null);
  protected readonly decideOpen = signal(false);
  protected readonly undeciding = signal<CuratorGap | null>(null);
  protected readonly undecideOpen = signal(false);
  protected readonly rowId = (g: CuratorGap): string => g.key;
  protected readonly outcomeBadge = OUTCOME_BADGE;

  private readonly percent = computed(
    () => new Intl.NumberFormat(this.i18n.locale(), { style: "percent", maximumFractionDigits: 0 }),
  );
  private readonly twoDigits = computed(
    () =>
      new Intl.NumberFormat(this.i18n.locale(), {
        minimumFractionDigits: 2,
        maximumFractionDigits: 2,
      }),
  );

  protected readonly summary = computed(() => {
    const r = this.report();
    return r === null
      ? ""
      : this.i18n.t("curator.gaps.summary", {
          searches: r.searches,
          groups: r.groups,
          candidates: r.candidate_total,
        });
  });
  protected readonly hint = computed(() =>
    this.i18n.t("curator.gaps.hint", {
      min: this.report()?.min_searches ?? 2,
      distance: this.twoDigits().format(this.report()?.weak_distance ?? 0.5),
    }),
  );

  protected async loadMore(): Promise<void> {
    const current = this.report();
    if (!current?.candidate_next_cursor) return;
    try {
      const next = await this.api.curatorGaps(this.days(), current.candidate_next_cursor);
      this.report.set({ ...next, candidates: [...current.candidates, ...next.candidates] });
    } catch (e) {
      this.error.set(this.i18n.error(e));
    }
  }
  protected readonly undecideMessage = computed(() =>
    this.i18n.t("curator.gaps.undecide.message", { term: this.undeciding()?.term ?? "" }),
  );

  private readonly termColumn = (): DataGridColumn<CuratorGap> => ({
    id: "term",
    header: this.i18n.t("curator.gaps.col.term"),
    value: (g) => g.term,
    sortable: false,
  });
  private readonly searchesColumn = (): DataGridColumn<CuratorGap> => ({
    id: "searches",
    header: this.i18n.t("curator.gaps.col.searches"),
    value: (g) =>
      this.i18n.t("curator.gaps.searches", { count: g.searches, web: g.web, mcp: g.mcp }),
    sortable: false,
    width: "13rem",
  });

  protected readonly candidateColumns = computed<readonly DataGridColumn<CuratorGap>[]>(() => {
    this.i18n.language();
    return [
      this.termColumn(),
      this.searchesColumn(),
      {
        id: "distance",
        header: this.i18n.t("curator.gaps.col.distance"),
        value: (g) => this.distance(g),
        sortable: false,
        width: "9rem",
      },
      {
        id: "fullText",
        header: this.i18n.t("curator.gaps.col.fullText"),
        value: (g) => this.percent().format(g.full_text_share),
        sortable: false,
        width: "8rem",
      },
      {
        id: "top",
        header: this.i18n.t("curator.gaps.col.top"),
        value: (g) => g.top_title,
        sortable: false,
      },
      {
        id: "lastDay",
        header: this.i18n.t("curator.gaps.col.lastDay"),
        value: (g) => this.i18n.date(g.last_day),
        sortable: false,
        width: "8rem",
      },
      ...(this.canDecide()
        ? [{ id: "actions", header: "", value: () => "", sortable: false, width: "9rem" }]
        : []),
    ];
  });

  protected readonly decidedColumns = computed<readonly DataGridColumn<CuratorGap>[]>(() => {
    this.i18n.language();
    return [
      this.termColumn(),
      {
        id: "outcome",
        header: this.i18n.t("curator.gaps.col.outcome"),
        value: (g) => (g.decision === null ? "" : this.i18n.t(OUTCOME_LABELS[g.decision.outcome])),
        sortable: false,
        width: "9rem",
      },
      {
        id: "reason",
        header: this.i18n.t("curator.col.reason"),
        value: (g) => g.decision?.reason ?? "",
        sortable: false,
      },
      {
        id: "reference",
        header: this.i18n.t("curator.gaps.col.reference"),
        value: (g) => g.decision?.reference || "—",
        sortable: false,
        width: "9rem",
      },
      this.searchesColumn(),
      {
        id: "decided",
        header: this.i18n.t("curator.gaps.col.decided"),
        value: (g) =>
          g.decision === null
            ? ""
            : this.i18n.t("curator.gaps.decidedBy", {
                date: this.i18n.date(g.decision.decided_at),
                name: g.decision.decided_by_name,
              }),
        sortable: false,
        width: "10rem",
      },
      ...(this.canDecide()
        ? [{ id: "actions", header: "", value: () => "", sortable: false, width: "12rem" }]
        : []),
    ];
  });

  constructor() {
    effect(() => {
      this.days();
      untracked(() => void this.reload());
    });
  }

  protected distance(g: CuratorGap): string {
    return g.median_distance === null
      ? this.i18n.t("curator.gaps.noVectorHit")
      : this.twoDigits().format(g.median_distance);
  }

  protected outcomeLabel(outcome: CuratorGapOutcome): string {
    return this.i18n.t(OUTCOME_LABELS[outcome]);
  }

  protected windowLabel(days: number): string {
    return this.i18n.t("curator.gaps.windowDays", { count: days });
  }

  protected pickWindow(event: Event): void {
    if (!(event.target instanceof HTMLSelectElement)) return;
    const chosen = event.target.value;
    const days = WINDOWS.find((d) => String(d) === chosen);
    if (days !== undefined) this.days.set(days);
  }

  protected async reload(): Promise<void> {
    try {
      this.report.set(await this.api.curatorGaps(this.days()));
      this.error.set(null);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    }
  }

  protected decide(gap: CuratorGap): void {
    this.deciding.set(gap);
    this.decideOpen.set(true);
  }

  protected askUndecide(gap: CuratorGap): void {
    this.undeciding.set(gap);
    this.undecideOpen.set(true);
  }

  protected decided(): void {
    this.notifications.show({ status: "positive", title: this.i18n.t("curator.gaps.decide.done") });
    void this.reload();
  }

  protected readonly undecide = async (): Promise<void> => {
    const gap = this.undeciding();
    if (gap === null) return;
    await this.api.undecideGap(gap.key);
    this.notifications.show({
      status: "positive",
      title: this.i18n.t("curator.gaps.undecide.done"),
    });
    await this.reload();
  };
}
