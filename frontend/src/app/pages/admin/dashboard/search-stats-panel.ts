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
import { Alert, Meter, Sparkline, type SparkPoint } from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import { AdminApi } from "../api";
import type { SearchChannel, SearchStats } from "../schemas";

/**
 * Searches over the chosen period, by day and by origin (the web interface or an agent over MCP),
 * and the most searched terms of one origin as a ranking: what people look for, never who
 * (the counter is anonymous, migration 0027). The origins are ranked apart: an agent's sentences
 * would bury the terms people type.
 */
@Component({
  selector: "app-search-stats-panel",
  imports: [Alert, Meter, Sparkline, TranslatePipe],
  template: `
    <section class="panel">
      <h2>{{ "admin.search.title" | t }}</h2>
      @if (summary()) {
        <p class="note">{{ summary() }}</p>
      }
      @if (error(); as text) {
        <cng-alert status="negative">{{ text }}</cng-alert>
      }
      @if (stats() === null && error() === null) {
        <p class="note">{{ "common.loading" | t }}</p>
      }
      @if (stats(); as s) {
        @if (total() === 0) {
          <p class="note">{{ "admin.search.none" | t }}</p>
        } @else {
          <div class="pair">
            <div class="sparks">
              <h3>{{ "admin.search.perDay" | t }}</h3>
              <div class="spark-row">
                <span>{{ "admin.search.channel.web" | t }} · {{ s.by_channel.web }}</span>
                <cng-sparkline [label]="'admin.search.channel.web' | t" [points]="webPoints()" height="3rem" variant="impulse" />
              </div>
              <div class="spark-row">
                <span>{{ "admin.search.channel.mcp" | t }} · {{ s.by_channel.mcp }}</span>
                <cng-sparkline [label]="'admin.search.channel.mcp' | t" [points]="mcpPoints()" height="3rem" variant="impulse" color="var(--cng-amber-600)" />
              </div>
            </div>
            <div class="sparks">
              <h3>{{ "admin.search.topTerms" | t }}</h3>
              <div class="tabs" role="group" [attr.aria-label]="'admin.search.topTerms' | t">
                <button
                  class="tab"
                  type="button"
                  [attr.aria-pressed]="channel() === 'web'"
                  (click)="channel.set('web')"
                >
                  {{ "admin.search.channel.web" | t }}
                </button>
                <button
                  class="tab"
                  type="button"
                  [attr.aria-pressed]="channel() === 'mcp'"
                  (click)="channel.set('mcp')"
                >
                  {{ "admin.search.channel.mcp" | t }}
                </button>
              </div>
              @if (s.top.length === 0) {
                <p class="note">{{ "admin.search.noneInChannel" | t }}</p>
              } @else {
                <ul class="rank">
                  @for (entry of s.top; track entry.term) {
                    <li>
                      <span class="label">{{ entry.term }}</span>
                      <span class="count">{{ entry.searches }}</span>
                      <cng-meter [label]="entry.term" [value]="entry.searches" [min]="0" [max]="topMax()" [valueText]="'' + entry.searches" />
                    </li>
                  }
                </ul>
              }
            </div>
          </div>
        }
      }
    </section>
  `,
  styleUrl: "./panel.css",
  styles: `
    .tabs {
      display: flex;
      gap: var(--cng-space-2);
    }
    .tab {
      padding: var(--cng-space-1) var(--cng-space-3);
      color: var(--cng-text);
      background: none;
      border: 1px solid var(--cng-border-subtle);
      border-radius: var(--cng-radius-control, 2px);
      cursor: pointer;
    }
    .tab[aria-pressed="true"] {
      color: var(--cng-brand);
      border-color: var(--cng-brand);
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class SearchStatsPanel {
  readonly days = input.required<number>();

  private readonly api = inject(AdminApi);
  private readonly i18n = inject(I18n);
  protected readonly channel = signal<SearchChannel>("web");
  protected readonly stats = signal<SearchStats | null>(null);
  protected readonly error = signal<string | null>(null);

  protected readonly total = computed(() => {
    const s = this.stats();
    return s === null ? 0 : s.by_channel.web + s.by_channel.mcp;
  });
  protected readonly topMax = computed(() =>
    Math.max(1, ...(this.stats()?.top ?? []).map((t) => t.searches)),
  );
  protected readonly summary = computed(() => {
    const s = this.stats();
    return s === null
      ? ""
      : this.i18n.t("admin.search.summary", {
          searches: this.i18n.t("admin.search.count", { count: this.total() }),
          terms: this.i18n.t("admin.search.distinct", { count: s.distinct_terms }),
        });
  });
  protected readonly webPoints = computed<readonly SparkPoint[]>(() =>
    (this.stats()?.daily ?? []).map((d) => ({ time: new Date(d.day), value: d.web })),
  );
  protected readonly mcpPoints = computed<readonly SparkPoint[]>(() =>
    (this.stats()?.daily ?? []).map((d) => ({ time: new Date(d.day), value: d.mcp })),
  );

  constructor() {
    effect((onCleanup) => {
      const days = this.days();
      const channel = this.channel();
      let cancelled = false;
      onCleanup(() => {
        cancelled = true;
      });
      untracked(() => {
        this.stats.set(null);
        this.api
          .searchStats(days, channel)
          .then((s) => {
            if (cancelled) return;
            this.stats.set(s);
            this.error.set(null);
          })
          .catch((e: unknown) => {
            if (!cancelled) this.error.set(this.i18n.error(e));
          });
      });
    });
  }
}
