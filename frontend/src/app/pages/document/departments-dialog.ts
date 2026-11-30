import {
  ChangeDetectionStrategy,
  Component,
  computed,
  inject,
  input,
  model,
  output,
  signal,
} from "@angular/core";
import { Alert, Button, Modal, ModalFooter, Select } from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../i18n/i18n";
import { type Department, type DocumentDepartmentRef, KnowledgeApi } from "../knowledge/api";

/**
 * Assign and unassign a document's departments. Removing its last one moves the document to
 * "Unassigned" (the backend's orphan trigger) rather than making it invisible; an admin then
 * reassigns it from the departments page.
 */
@Component({
  selector: "app-departments-dialog",
  imports: [Alert, Button, Modal, ModalFooter, Select, TranslatePipe],
  template: `
    <cng-modal
      [open]="open()"
      (openChange)="close($event)"
      [heading]="'knowledge.deptModal.title' | t"
      size="small"
      [dismissible]="!busy()"
      [closeLabel]="'knowledge.deptModal.done' | t"
    >
      <p>{{ "knowledge.deptModal.hint" | t }}</p>
      @if (error(); as text) {
        <cng-alert status="negative">{{ text }}</cng-alert>
      }
      <ul class="list">
        @for (d of current(); track d.id) {
          <li>
            <span>{{ label(d.name, d.system_slug) }}</span>
            <button
              cngButton="ghost"
              type="button"
              [disabled]="busy()"
              [attr.aria-label]="'knowledge.deptModal.remove' | t: { name: d.name }"
              (click)="remove(d.id)"
            >
              ×
            </button>
          </li>
        } @empty {
          <li class="empty">{{ "knowledge.deptModal.none" | t }}</li>
        }
      </ul>
      <div class="add">
        <select
          cngSelect
          [attr.aria-label]="'knowledge.deptModal.selectAria' | t"
          [disabled]="busy()"
          (change)="pick($event)"
        >
          <option value="" [selected]="toAdd() === ''">{{ "knowledge.deptModal.addPlaceholder" | t }}</option>
          @for (d of addable(); track d.id) {
            <option [value]="d.id" [selected]="toAdd() === d.id">{{ label(d.name, d.system_slug) }}</option>
          }
        </select>
        <button cngButton="secondary" type="button" [disabled]="busy() || toAdd() === ''" (click)="add()">
          {{ "knowledge.deptModal.add" | t }}
        </button>
      </div>
      <ng-container cngModalFooter>
        <button cngButton="primary" type="button" [disabled]="busy()" (click)="open.set(false)">
          {{ "knowledge.deptModal.done" | t }}
        </button>
      </ng-container>
    </cng-modal>
  `,
  styles: `
    .list {
      list-style: none;
      margin: 0 0 var(--cng-space-4);
      padding: 0;
      display: grid;
      gap: var(--cng-space-2);
    }
    .list li {
      display: flex;
      align-items: center;
      justify-content: space-between;
    }
    .empty {
      color: var(--cng-text-secondary);
    }
    .add {
      display: flex;
      gap: var(--cng-space-3);
    }
    .add select {
      flex: 1;
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DepartmentsDialog {
  readonly open = model(false);
  readonly documentId = input.required<string>();
  readonly current = input.required<readonly DocumentDepartmentRef[]>();
  /** Departments the caller may file a document under. */
  readonly departments = input.required<readonly Department[]>();
  readonly changed = output<void>();

  private readonly api = inject(KnowledgeApi);
  private readonly i18n = inject(I18n);
  protected readonly toAdd = signal("");
  protected readonly busy = signal(false);
  protected readonly error = signal<string | null>(null);

  /** Real departments and Public; not the orphan bucket, which a document only reaches by losing its last one. */
  protected readonly addable = computed(() => {
    const have = new Set(this.current().map((d) => d.id));
    return this.departments().filter((d) => !have.has(d.id) && d.system_slug !== "orphan");
  });

  protected label(name: string, systemSlug: string): string {
    if (systemSlug === "public") return this.i18n.t("knowledge.department.public");
    if (systemSlug === "orphan") return this.i18n.t("knowledge.department.unassigned");
    return name;
  }

  protected pick(event: Event): void {
    if (event.target instanceof HTMLSelectElement) this.toAdd.set(event.target.value);
  }

  protected close(open: boolean): void {
    if (!open && !this.busy()) this.open.set(false);
  }

  protected async add(): Promise<void> {
    if (this.toAdd() === "") return;
    await this.run(() => this.api.assignDepartment(this.documentId(), this.toAdd()));
    this.toAdd.set("");
  }

  protected remove(departmentId: string): Promise<void> {
    return this.run(() => this.api.unassignDepartment(this.documentId(), departmentId));
  }

  private async run(change: () => Promise<void>): Promise<void> {
    this.busy.set(true);
    this.error.set(null);
    try {
      await change();
      this.changed.emit();
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.busy.set(false);
    }
  }
}
