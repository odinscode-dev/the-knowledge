import { ChangeDetectionStrategy, Component, computed, inject } from "@angular/core";
import { RouterLink } from "@angular/router";
import { Badge, type BadgeStatus } from "@odinscode/carbide-ng-core";
import {
  EXPIRING_FILTER,
  HeaderCounts,
  LAPSED_FILTER,
  PENDING_FILTER,
  REJECTED_FILTER,
} from "../api/header-counts";
import { Session } from "../api/session";
import { I18n } from "../i18n/i18n";
import type { DocumentFilter } from "../pages/knowledge/documentFilter";
import { EXPIRING_DAYS } from "../pages/knowledge/documentFilter";
import { INITIAL_VIEW, viewToParams } from "../pages/knowledge/view";

interface Entry {
  readonly id: string;
  readonly label: string;
  readonly count: number | null;
  readonly status: BadgeStatus;
  readonly params: Record<string, string | null>;
}

/** The query of the search page that opens the list a count was taken from. */
function listOf(filter: DocumentFilter): Record<string, string | null> {
  return viewToParams({ ...INITIAL_VIEW, filter });
}

/** The header's status strip: each figure is a way into the list behind it. */
@Component({
  selector: "app-header-status",
  imports: [Badge, RouterLink],
  template: `
    <nav class="strip" [attr.aria-label]="label()">
      @for (entry of entries(); track entry.id) {
        <a class="entry" routerLink="/search" [queryParams]="entry.params">
          <span class="text">{{ entry.label }}</span>
          @if (entry.count === null) {
            <span class="unknown">—</span>
          } @else {
            <cng-badge [status]="entry.count > 0 ? entry.status : 'neutral'">{{ entry.count }}</cng-badge>
          }
        </a>
      }
    </nav>
  `,
  styles: `
    .strip {
      display: flex;
      flex-wrap: wrap;
      align-items: center;
      gap: var(--cng-space-4);
    }
    .entry {
      display: inline-flex;
      align-items: center;
      gap: var(--cng-space-2);
      color: inherit;
      text-decoration: none;
      font-size: var(--cng-fs-small);
    }
    .entry:hover .text {
      text-decoration: underline;
    }
    @media (max-width: 70rem) {
      .text {
        display: none;
      }
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class HeaderStatus {
  private readonly counts = inject(HeaderCounts);
  private readonly session = inject(Session);
  private readonly i18n = inject(I18n);

  protected readonly label = computed(() => this.i18n.t("header.status.label"));

  /** Only who may approve sees what awaits approval. */
  protected readonly entries = computed<readonly Entry[]>(() => {
    this.i18n.language();
    const t = (key: Parameters<I18n["t"]>[0], params?: Record<string, number>) =>
      this.i18n.t(key, params);
    const pending: Entry = {
      id: "pending",
      label: t("header.status.pending"),
      count: this.counts.pending(),
      status: "info",
      params: listOf(PENDING_FILTER),
    };
    const rejected: Entry = {
      id: "rejected",
      label: t("header.status.rejected"),
      count: this.counts.rejected(),
      status: "negative",
      params: listOf(REJECTED_FILTER),
    };
    const expiring: Entry = {
      id: "expiring",
      label: t("header.status.expiring", { days: EXPIRING_DAYS }),
      count: this.counts.expiring(),
      status: "critical",
      params: listOf(EXPIRING_FILTER),
    };
    const lapsed: Entry = {
      id: "lapsed",
      label: t("header.status.lapsed"),
      count: this.counts.lapsed(),
      status: "negative",
      params: listOf(LAPSED_FILTER),
    };
    return this.session.canApprove()
      ? [pending, rejected, expiring, lapsed]
      : [rejected, expiring, lapsed];
  });
}
