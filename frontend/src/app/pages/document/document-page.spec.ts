import { provideZonelessChangeDetection } from "@angular/core";
import { TestBed } from "@angular/core/testing";
import { provideRouter, Router, withComponentInputBinding } from "@angular/router";
import { RouterTestingHarness } from "@angular/router/testing";
import { ApiError } from "../../api/http";
import { I18n } from "../../i18n/i18n";
import { button, settle } from "../../testing/grid";
import { type DocumentDetail, KnowledgeApi } from "../knowledge/api";
import { DocumentApi, type DocumentUpdate } from "./api";
import { DocumentPage } from "./document-page";

function detail(id: string, title: string, chunks: string[]): DocumentDetail {
  return {
    document_id: id,
    title,
    departments: [],
    approved: true,
    rejected: false,
    valid: true,
    expired: false,
    chunk_count: chunks.length,
    created_at: "2026-11-01T10:00:00Z",
    updated_at: "2026-11-01T10:00:00Z",
    content_type: "text/markdown",
    graph_status: "ok",
    version_counter: 0,
    text: chunks.join(""),
    chunks: chunks.map((content, i) => ({ chunk_index: i, content })),
    permissions: { edit: true, approve: false, reject: false, purge_versions: false },
  };
}

/** The server's documents by id; `update` changes the stored one like the real server would. */
function fakes(documents: Record<string, DocumentDetail>) {
  const stored = { ...documents };
  const knowledge = {
    document: vi.fn(async (id: string) => {
      const d = stored[id];
      if (d === undefined) throw new ApiError(404, "not_found", "not found");
      return d;
    }),
    documentDepartments: vi.fn(async () => []),
    departments: vi.fn(async () => []),
    attachments: vi.fn(async () => []),
  };
  const api = {
    versions: vi.fn(async () => []),
    update: vi.fn(async (id: string, change: DocumentUpdate) => {
      const d = stored[id];
      if (d === undefined) return;
      const chunks = change.chunks ?? [change.text];
      stored[id] = { ...detail(id, change.title, chunks), version_counter: d.version_counter + 1 };
    }),
    approve: vi.fn(async () => undefined),
    delete: vi.fn(async () => undefined),
  };
  return { knowledge, api };
}

async function openDocument(url: string, f: ReturnType<typeof fakes>) {
  TestBed.configureTestingModule({
    providers: [
      provideZonelessChangeDetection(),
      provideRouter(
        [
          { path: "documents/:id", component: DocumentPage },
          { path: "documents/:id/:tab", component: DocumentPage },
        ],
        withComponentInputBinding(),
      ),
      { provide: KnowledgeApi, useValue: f.knowledge },
      { provide: DocumentApi, useValue: f.api },
    ],
  });
  await TestBed.inject(I18n).use("en");
  const harness = await RouterTestingHarness.create();
  await harness.navigateByUrl(url, DocumentPage);
  const element = harness.routeNativeElement as HTMLElement;
  document.body.append(element);
  await settle();
  return element;
}

function type(field: HTMLInputElement | HTMLTextAreaElement | null | undefined, value: string) {
  if (field == null) throw new Error("no such field");
  field.value = value;
  field.dispatchEvent(new Event("input"));
}

describe("DocumentPage load, edit, save", () => {
  afterEach(() => {
    TestBed.resetTestingModule();
    document.body.replaceChildren();
  });

  it("loads the document and shows its title and text", async () => {
    const f = fakes({ d1: detail("d1", "Pump manual", ["Install the pump."]) });
    const page = await openDocument("/documents/d1", f);
    expect(f.knowledge.document).toHaveBeenCalledWith("d1");
    expect(page.textContent).toContain("Pump manual");
    expect(page.textContent).toContain("Install the pump.");
  });

  it("edits title and a passage, saves them and shows the saved state", async () => {
    const f = fakes({
      d1: detail("d1", "Pump manual", ["## Setup\nTwo screws.\n", "## Operation\nNever dry."]),
    });
    const page = await openDocument("/documents/d1", f);
    button(page, "Edit")?.click();
    await settle();

    type(page.querySelector<HTMLInputElement>("app-edit-tab input"), "Pump manual v2");
    await settle();
    const passages = page.querySelectorAll<HTMLTextAreaElement>("app-edit-tab textarea");
    expect(passages).toHaveLength(2);
    type(passages[1], "## Operation\nNever let it run dry.");
    await settle();
    button(page, "Save")?.click();
    await settle();

    expect(f.api.update).toHaveBeenCalledWith("d1", {
      title: "Pump manual v2",
      text: "## Setup\nTwo screws.\n## Operation\nNever let it run dry.",
      content_type: "text/markdown",
      chunks: ["## Setup\nTwo screws.\n", "## Operation\nNever let it run dry."],
    });
    // Back to reading, with what the server now holds.
    expect(page.querySelector("app-edit-tab")).toBeNull();
    expect(f.knowledge.document).toHaveBeenCalledTimes(2);
    expect(f.api.versions).toHaveBeenCalledTimes(2);
    expect(page.textContent).toContain("Pump manual v2");
    expect(page.textContent).toContain("Never let it run dry.");
  });

  it("does not send a draft with an empty title", async () => {
    const f = fakes({ d1: detail("d1", "Pump manual", ["Install the pump."]) });
    const page = await openDocument("/documents/d1", f);
    button(page, "Edit")?.click();
    await settle();
    type(page.querySelector<HTMLInputElement>("app-edit-tab input"), "   ");
    await settle();
    button(page, "Save")?.click();
    await settle();
    expect(f.api.update).not.toHaveBeenCalled();
    expect(page.textContent).toContain("The title must not be empty.");
    expect(page.querySelector("app-edit-tab")).not.toBeNull();
  });

  it("keeps the editor open with the draft when saving fails", async () => {
    const f = fakes({ d1: detail("d1", "Pump manual", ["Install the pump."]) });
    f.api.update.mockRejectedValueOnce(new ApiError(409, "test_conflict", "changed meanwhile"));
    const page = await openDocument("/documents/d1", f);
    button(page, "Edit")?.click();
    await settle();
    type(page.querySelector<HTMLInputElement>("app-edit-tab input"), "Renamed");
    await settle();
    button(page, "Save")?.click();
    await settle();
    expect(page.querySelector("app-edit-tab")).not.toBeNull();
    expect(page.querySelector<HTMLInputElement>("app-edit-tab input")?.value).toBe("Renamed");
    expect(page.textContent).toContain("changed meanwhile");
  });

  it("following a link to another document shows that one, not a late answer for the first", async () => {
    const f = fakes({
      d1: detail("d1", "First doc", ["one"]),
      d2: detail("d2", "Second doc", ["two"]),
    });
    let releaseFirst!: () => void;
    const firstHeld = new Promise<void>((r) => {
      releaseFirst = r;
    });
    const page = await openDocument("/documents/d2", f);
    const answer = f.knowledge.document.getMockImplementation();
    f.knowledge.document.mockImplementation(async (id: string) => {
      if (id === "d1") await firstHeld;
      return answer === undefined ? detail(id, id, []) : answer(id);
    });
    await TestBed.inject(Router).navigateByUrl("/documents/d1");
    await settle();
    expect(f.knowledge.document).toHaveBeenLastCalledWith("d1");
    await TestBed.inject(Router).navigateByUrl("/documents/d2");
    await settle();
    expect(page.textContent).toContain("Second doc");
    releaseFirst();
    await settle();
    expect(page.textContent).toContain("Second doc");
    expect(page.textContent).not.toContain("First doc");
  });
});
