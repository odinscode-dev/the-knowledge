import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  inject,
  input,
  model,
  output,
  signal,
  untracked,
} from "@angular/core";
import { Alert, Button, Modal, ModalFooter, Select } from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../../i18n/i18n";
import {
  type AttachedGroup,
  type Department,
  type Group,
  KnowledgeApi,
  type OrphanedDocument,
} from "../../knowledge/api";

/**
 * For a normal department, its access (which groups may see it); for the reserved “Unassigned”
 * one, the orphaned documents awaiting a department.
 */
@Component({
  selector: "app-department-detail-dialog",
  imports: [Alert, Button, Modal, ModalFooter, Select, TranslatePipe],
  templateUrl: "./department-detail-dialog.html",
  styleUrl: "./department-detail-dialog.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DepartmentDetailDialog {
  readonly open = model(false);
  readonly department = input<Department | null>(null);
  /** All departments the caller sees: reassignment targets and the Public id. */
  readonly departments = input.required<readonly Department[]>();
  /** Groups the caller may attach: their writable set. */
  readonly groups = input.required<readonly Group[]>();
  readonly canManageAccess = input(false);
  readonly changed = output<void>();

  private readonly api = inject(KnowledgeApi);
  protected readonly i18n = inject(I18n);

  protected readonly attached = signal<readonly AttachedGroup[]>([]);
  protected readonly orphans = signal<readonly OrphanedDocument[]>([]);
  protected readonly toAdd = signal("");
  protected readonly error = signal<string | null>(null);

  protected readonly isPublic = computed(() => this.department()?.system_slug === "public");
  protected readonly isOrphan = computed(() => this.department()?.system_slug === "orphan");
  protected readonly heading = computed(() => {
    const d = this.department();
    if (d === null) return "";
    if (d.system_slug === "orphan") return this.i18n.t("admin.departments.orphan.title");
    return d.system_slug === "public" ? this.i18n.t("knowledge.department.public") : d.name;
  });
  protected readonly addable = computed(() => {
    const have = new Set(this.attached().map((g) => g.id));
    return this.groups().filter((g) => !have.has(g.id));
  });
  protected readonly publicId = computed(
    () => this.departments().find((d) => d.system_slug === "public")?.id ?? null,
  );
  /** Real, assignable departments: not the reserved ones. */
  protected readonly targets = computed(() =>
    this.departments().filter((d) => d.system_slug === ""),
  );

  constructor() {
    effect(() => {
      const d = this.department();
      if (!this.open() || d === null) return;
      untracked(() => {
        this.error.set(null);
        this.toAdd.set("");
        void this.load(d);
      });
    });
  }

  private async load(d: Department): Promise<void> {
    try {
      if (d.system_slug === "orphan") this.orphans.set(await this.api.orphanedDocuments());
      else if (d.system_slug === "public") this.attached.set([]);
      else this.attached.set(await this.api.departmentGroups(d.id));
    } catch {
      this.attached.set([]);
      this.orphans.set([]);
    }
  }

  protected pick(event: Event): void {
    if (event.target instanceof HTMLSelectElement) this.toAdd.set(event.target.value);
  }

  protected async add(): Promise<void> {
    const d = this.department();
    if (d === null || this.toAdd() === "") return;
    await this.run(async () => {
      await this.api.attachGroup(d.id, this.toAdd());
      this.toAdd.set("");
      await this.load(d);
    });
  }

  protected async remove(groupId: string): Promise<void> {
    const d = this.department();
    if (d === null) return;
    await this.run(async () => {
      await this.api.detachGroup(d.id, groupId);
      await this.load(d);
    });
  }

  /**
   * Reassign: add the new department first, then remove the orphan link. That order keeps the
   * document from bouncing back into orphan mid-move (migration 0019's after-delete trigger).
   */
  protected async reassign(documentId: string, event: Event): Promise<void> {
    const d = this.department();
    const select = event.target;
    if (d === null || !(select instanceof HTMLSelectElement) || select.value === "") return;
    const target = select.value;
    await this.run(async () => {
      await this.api.assignDepartment(documentId, target);
      await this.api.unassignDepartment(documentId, d.id);
      await this.load(d);
    });
  }

  private async run(work: () => Promise<void>): Promise<void> {
    this.error.set(null);
    try {
      await work();
      this.changed.emit();
    } catch (e) {
      this.error.set(this.i18n.error(e));
    }
  }
}
