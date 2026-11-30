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
import {
  Alert,
  Button,
  Checkbox,
  Choice,
  FileUpload,
  FormField,
  Input,
  Modal,
  ModalFooter,
} from "@odinscode/carbide-ng-core";
import { I18n, TranslatePipe } from "../../i18n/i18n";
import { type Department, KnowledgeApi, type UploadResult } from "./api";

/**
 * Upload a document: pick a file, name it, and file it under one or more departments.
 * At least one is required, and Public (visible to everyone) only
 * when ticked on purpose. The backend stores the original byte for byte and renders a
 * preview for Office formats, but does not extract or index its text: nothing uploaded
 * here is searchable until an agent reads it and adds its content.
 */
@Component({
  selector: "app-upload-dialog",
  imports: [
    Alert,
    Button,
    Checkbox,
    Choice,
    FileUpload,
    FormField,
    Input,
    Modal,
    ModalFooter,
    TranslatePipe,
  ],
  templateUrl: "./upload-dialog.html",
  styleUrl: "./upload-dialog.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class UploadDialog {
  readonly open = model(false);
  /** The signed-in person's own name, recorded as the author and never an editable field. */
  readonly createdByName = input.required<string>();
  /** Admin/supervisor choose between approved at once and waiting for approval. */
  readonly canChooseApproval = input(false);
  /** The departments the caller may file under: the real ones and the reserved Public. */
  readonly departments = input.required<readonly Department[]>();
  readonly uploaded = output<UploadResult>();

  private readonly api = inject(KnowledgeApi);
  protected readonly i18n = inject(I18n);

  protected readonly files = signal<readonly File[]>([]);
  protected readonly title = signal("");
  protected readonly selected = signal<readonly string[]>([]);
  protected readonly approveNow = signal(true);
  protected readonly busy = signal(false);
  protected readonly error = signal<string | null>(null);

  protected readonly file = computed<File | null>(() => this.files()[0] ?? null);
  private readonly publicId = computed(
    () => this.departments().find((d) => d.system_slug === "public")?.id ?? "",
  );
  protected readonly hasRealDepartment = computed(() =>
    this.departments().some((d) => d.system_slug === ""),
  );
  protected readonly canSubmit = computed(
    () =>
      this.file() !== null &&
      this.selected().length > 0 &&
      this.hasRealDepartment() &&
      !this.busy(),
  );
  protected readonly hint = computed(() => {
    this.i18n.language();
    if (!this.hasRealDepartment()) return this.i18n.t("knowledge.upload.noDepartments");
    const selected = this.selected();
    if (selected.length === 0) return this.i18n.t("knowledge.upload.pickDepartment");
    if (selected.includes(this.publicId())) return this.i18n.t("knowledge.upload.publicVisible");
    return this.i18n.t("knowledge.upload.restricted", { count: selected.length });
  });

  constructor() {
    // Every opening starts empty.
    effect(() => {
      if (!this.open()) return;
      untracked(() => {
        this.files.set([]);
        this.title.set("");
        this.selected.set([]);
        this.approveNow.set(true);
        this.error.set(null);
      });
    });
  }

  protected label(d: Department): string {
    return d.system_slug === "public" ? this.i18n.t("knowledge.upload.publicName") : d.name;
  }

  protected toggle(id: string, on: boolean): void {
    this.selected.update((s) => (on ? [...s, id] : s.filter((x) => x !== id)));
  }

  protected typedTitle(event: Event): void {
    if (event.target instanceof HTMLInputElement) this.title.set(event.target.value);
  }

  protected checked(event: Event): boolean {
    return event.target instanceof HTMLInputElement && event.target.checked;
  }

  protected close(open: boolean): void {
    if (!open && !this.busy()) this.open.set(false);
  }

  protected async submit(): Promise<void> {
    const file = this.file();
    if (file === null) return;
    this.busy.set(true);
    this.error.set(null);
    try {
      const result = await this.api.upload({
        file,
        title: this.title(),
        createdByName: this.createdByName(),
        departmentIds: this.selected(),
        ...(this.canChooseApproval() ? { approveNow: this.approveNow() } : {}),
      });
      this.open.set(false);
      this.uploaded.emit(result);
    } catch (e) {
      this.error.set(this.i18n.error(e));
    } finally {
      this.busy.set(false);
    }
  }
}
