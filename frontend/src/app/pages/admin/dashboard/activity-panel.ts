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
import {
  Alert,
  Meter,
  ShareBar,
  type SharePart,
  Sparkline,
  type SparkPoint,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import { isMessageKey } from "../../../i18n/translate";
import { AdminApi } from "../api";
import type { AuditStats } from "../schemas";

const CHANNEL_COLOR = {
  web: "var(--cng-blue-600)",
  api: "var(--cng-amber-600)",
  system: "var(--cng-green-600)",
} as const;

/**
 * What the audit trail says was written in the period: per day (by who: a person in the web
 * interface or an agent on a token), as a share, and by kind of change. Counts only; the events
 * themselves are in the audit log below.
 */
@Component({
  selector: "app-activity-panel",
  imports: [Alert, Meter, ShareBar, Sparkline, TranslatePipe],
  template: `
    <section class="panel">
      <h2>{{ "admin.activity.title" | t }}</h2>
      @if (stats(); as s) {
        <p class="note">{{ "admin.activity.count" | t: { count: s.total } }}</p>
      }
      @if (error(); as text) {
        <cng-alert status="negative">{{ text }}</cng-alert>
      }
      @if (stats() === null && error() === null) {
        <p class="note">{{ "common.loading" | t }}</p>
      }
      @if (stats(); as s) {
        @if (s.total === 0) {
          <p class="note">{{ "admin.activity.none" | t }}</p>
        } @else {
          <div class="pair">
            <div class="sparks">
              <h3>{{ "admin.activity.perDay" | t }}</h3>
              <div class="spark-row">
                <span>{{ "admin.activity.channel.web" | t }}</span>
                <cng-sparkline [label]="'admin.activity.channel.web' | t" [points]="points('web')" height="3rem" variant="impulse" />
              </div>
              <div class="spark-row">
                <span>{{ "admin.activity.channel.api" | t }}</span>
                <cng-sparkline [label]="'admin.activity.channel.api' | t" [points]="points('api')" height="3rem" variant="impulse" color="var(--cng-amber-600)" />
              </div>
              @if (hasSystem()) {
                <div class="spark-row">
                  <span>{{ "admin.activity.channel.system" | t }}</span>
                  <cng-sparkline [label]="'admin.activity.channel.system' | t" [points]="points('sys')" height="3rem" variant="impulse" color="var(--cng-green-600)" />
                </div>
              }
              <h3>{{ "admin.activity.who" | t }}</h3>
              <cng-share-bar [parts]="channelParts()" [highlight]="null" [locale]="i18n.locale()" />
              <ul class="legend">
                @for (part of channelParts(); track part.label) {
                  <li><span class="swatch" [style.background]="part.color"></span>{{ part.label }}</li>
                }
              </ul>
            </div>
            <div class="sparks">
              <h3>{{ "admin.activity.what" | t }}</h3>
              <ul class="rank">
                @for (a of actions(); track a.label) {
                  <li>
                    <span class="label">{{ a.label }}</span>
                    <span class="count">{{ a.count }}</span>
                    <cng-meter [label]="a.label" [value]="a.count" [min]="0" [max]="actionsMax()" [valueText]="'' + a.count" />
                  </li>
                }
              </ul>
            </div>
          </div>
        }
      }
    </section>
  `,
  styleUrl: "./panel.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ActivityPanel {
  readonly days = input.required<number>();

  private readonly api = inject(AdminApi);
  protected readonly i18n = inject(I18n);
  protected readonly stats = signal<AuditStats | null>(null);
  protected readonly error = signal<string | null>(null);

  protected readonly hasSystem = computed(
    () => this.stats()?.by_channel.some((c) => c.channel === "system") ?? false,
  );

  protected readonly channelParts = computed<readonly SharePart[]>(() =>
    (this.stats()?.by_channel ?? []).map((c) => ({
      label: `${this.i18n.t(CHANNEL_LABELS[c.channel])} · ${c.count}`,
      value: c.count,
      color: CHANNEL_COLOR[c.channel],
    })),
  );

  /** An event kind the catalog has no label for (a new one) shows as its raw action and type. */
  protected readonly actions = computed(() =>
    (this.stats()?.by_action ?? []).map((a) => {
      const key = `admin.activity.action.${a.target_type}.${a.action}`;
      return {
        label: isMessageKey(key) ? this.i18n.t(key) : `${a.action} (${a.target_type})`,
        count: a.count,
      };
    }),
  );
  protected readonly actionsMax = computed(() =>
    Math.max(1, ...this.actions().map((a) => a.count)),
  );

  protected points(channel: "web" | "api" | "sys"): readonly SparkPoint[] {
    return (this.stats()?.daily ?? []).map((d) => ({ time: new Date(d.day), value: d[channel] }));
  }

  constructor() {
    effect((onCleanup) => {
      const days = this.days();
      let cancelled = false;
      onCleanup(() => {
        cancelled = true;
      });
      untracked(() => {
        this.stats.set(null);
        this.api
          .auditStats(days)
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

const CHANNEL_LABELS = {
  web: "admin.activity.channel.web",
  api: "admin.activity.channel.api",
  system: "admin.activity.channel.system",
} as const;
