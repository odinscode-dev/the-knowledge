import { ChangeDetectionStrategy, Component, computed, inject, input, model } from "@angular/core";
import { DomSanitizer } from "@angular/platform-browser";
import { Button, Modal, ModalFooter } from "@odinscode/carbide-ng-core";
import { TranslatePipe } from "../../i18n/i18n";
import { documentFileUrl, documentPreviewUrl, isInlineViewable } from "../knowledge/originalFile";

/**
 * The original file, in a modal. PDF and plain text/markdown render inline directly (the browser
 * can be trusted with those); a DOCX/XLSX/PPTX with a rendered preview shows THAT PDF instead:
 * the original itself never goes into the frame, only a guaranteed-valid PDF. With neither there
 * is only a download: raw bytes of a format the browser cannot render would be worse than
 * nothing. The download always fetches the ORIGINAL, never the preview.
 */
@Component({
  selector: "app-original-dialog",
  imports: [Button, Modal, ModalFooter, TranslatePipe],
  template: `
    <cng-modal [(open)]="open" [heading]="title()" size="large" [closeLabel]="'common.done' | t">
      @if (viewable()) {
        <iframe class="frame" [src]="frameUrl()" [title]="title()"></iframe>
      } @else {
        <p>{{ "knowledge.original.noPreview" | t: { type: typeSuffix() } }}</p>
      }
      <ng-container cngModalFooter>
        <a cngButton="secondary" [href]="downloadUrl()" target="_blank" rel="noopener">
          {{ "knowledge.original.download" | t }}
        </a>
      </ng-container>
    </cng-modal>
  `,
  styles: `
    .frame {
      inline-size: 100%;
      block-size: 70dvh;
      border: 0;
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class OriginalDialog {
  readonly open = model(false);
  readonly documentId = input.required<string>();
  readonly title = input.required<string>();
  readonly contentType = input<string | null>(null);
  readonly hasPreview = input(false);

  protected readonly downloadUrl = computed(() => documentFileUrl(this.documentId()));
  protected readonly viewable = computed(
    () => isInlineViewable(this.contentType()) || this.hasPreview(),
  );
  private readonly sanitizer = inject(DomSanitizer);
  // A frame source must be marked trusted. This one is always a path of our own server, built
  // from the encoded document id, never an address that came from a document.
  protected readonly frameUrl = computed(() =>
    this.sanitizer.bypassSecurityTrustResourceUrl(
      this.hasPreview() ? documentPreviewUrl(this.documentId()) : this.downloadUrl(),
    ),
  );
  protected readonly typeSuffix = computed(() => {
    const type = this.contentType();
    return type === null ? "" : ` (${type})`;
  });
}
