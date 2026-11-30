import {
  ChangeDetectionStrategy,
  Component,
  effect,
  inject,
  input,
  model,
  signal,
  untracked,
} from "@angular/core";
import { Alert, Button, Modal, ModalFooter, Select } from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import { AdminApi } from "../api";
import type { CuratorFinding, CuratorTwins } from "../schemas";

/**
 * The passages a duplicate candidate shares with each of its partners, side by side, so
 * a person can judge whether the two documents say the same thing. The curator never merges:
 * linking, updating or marking one invalid is the person's decision.
 */
@Component({
  selector: "app-twins-dialog",
  imports: [Alert, Button, Modal, ModalFooter, Select, TranslatePipe],
  template: `
    <cng-modal [(open)]="open" [heading]="'curator.twins.title' | t" size="large" [closeLabel]="'common.done' | t">
      <p class="note">{{ "curator.twins.hint" | t }}</p>
      @if (partners().length > 1) {
        <select cngSelect [attr.aria-label]="'curator.twins.title' | t" (change)="pick($event)">
          @for (p of partners(); track p.document_id; let i = $index) {
            <option [value]="p.document_id" [selected]="partner() === p.document_id">
              {{ "curator.twins.partner" | t: { number: i + 1, twins: p.twins } }}
            </option>
          }
        </select>
      }
      @if (error(); as text) {
        <cng-alert status="negative">{{ text }}</cng-alert>
      }
      @if (twins(); as t) {
        <div class="twins">
          <h3>{{ t.a.title || hidden() }}</h3>
          <h3>{{ t.b.title || hidden() }}</h3>
          @for (pair of t.pairs; track pair.index_a + ":" + pair.index_b) {
            <div class="text">
              <span class="note">{{ "curator.twins.passage" | t: { number: pair.index_a + 1 } }}</span>
              <pre>{{ pair.text_a || hidden() }}</pre>
            </div>
            <div class="text">
              <span class="note">{{ "curator.twins.passage" | t: { number: pair.index_b + 1 } }}</span>
              <pre>{{ pair.text_b || hidden() }}</pre>
            </div>
          } @empty {
            <p class="note">{{ "curator.twins.none" | t }}</p>
          }
        </div>
      } @else if (error() === null) {
        <p class="note">{{ "common.loading" | t }}</p>
      }
      <ng-container cngModalFooter>
        <button cngButton="primary" type="button" (click)="open.set(false)">{{ "common.done" | t }}</button>
      </ng-container>
    </cng-modal>
  `,
  styles: `
    .note {
      color: var(--cng-text-secondary);
      font-size: var(--cng-fs-small);
    }
    .twins {
      display: grid;
      grid-template-columns: 1fr 1fr;
      gap: var(--cng-space-3) var(--cng-space-4);
      margin-block-start: var(--cng-space-4);
    }
    h3 {
      margin: 0;
      font-size: var(--cng-fs-body);
    }
    pre {
      margin: 0;
      white-space: pre-wrap;
      overflow-wrap: anywhere;
      font-family: var(--cng-font-mono);
      font-size: var(--cng-fs-small);
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TwinsDialog {
  readonly open = model(false);
  readonly finding = input<CuratorFinding | null>(null);

  private readonly api = inject(AdminApi);
  private readonly i18n = inject(I18n);
  protected readonly partner = signal("");
  protected readonly twins = signal<CuratorTwins | null>(null);
  protected readonly error = signal<string | null>(null);

  constructor() {
    effect(() => {
      if (!this.open()) return;
      const first = this.partners()[0]?.document_id ?? "";
      untracked(() => this.partner.set(first));
    });
    effect(() => {
      const finding = this.finding();
      const partner = this.partner();
      if (!this.open() || finding === null || partner === "") return;
      untracked(() => void this.load(finding.document_id, partner));
    });
  }

  protected partners(): NonNullable<CuratorFinding["detail"]["partners"]> {
    return this.finding()?.detail.partners ?? [];
  }

  protected hidden(): string {
    return this.i18n.t("curator.hiddenDocument");
  }

  protected pick(event: Event): void {
    if (event.target instanceof HTMLSelectElement) this.partner.set(event.target.value);
  }

  private async load(documentId: string, partner: string): Promise<void> {
    this.twins.set(null);
    try {
      this.twins.set(await this.api.curatorTwins(documentId, partner));
      this.error.set(null);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    }
  }
}
