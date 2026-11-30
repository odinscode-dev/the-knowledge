import { signal } from "@angular/core";
import { TestBed } from "@angular/core/testing";
import { Api } from "../../api/http";
import { Session } from "../../api/session";
import { button, renderPage, settle } from "../../testing/grid";
import { TrashPage } from "./trash-page";

const DOC = {
  id: "d1",
  title: "Old plan",
  content_type: "text/markdown",
  created_by_name: "Ada",
  deleted_at: "2026-10-01T10:00:00Z",
  deleted_by_name: "Grace",
  purge_after: "2026-11-01T10:00:00Z",
  chunk_count: 2,
};

describe("TrashPage", () => {
  afterEach(() => {
    TestBed.resetTestingModule();
    document.body.replaceChildren();
  });

  function fakes(canApprove: boolean) {
    const send = vi.fn(async () => undefined);
    const api = { get: vi.fn(async () => ({ documents: [DOC] })), send };
    return {
      send,
      providers: [
        { provide: Api, useValue: api },
        { provide: Session, useValue: { canApprove: signal(canApprove) } },
      ],
    };
  }

  it("lists the deleted documents with who deleted them", async () => {
    const page = await renderPage(TrashPage, fakes(false).providers);
    expect(page.textContent).toContain("Old plan");
    expect(page.textContent).toContain("Grace");
  });

  it("offers restoring to everyone, and restoring calls the trash endpoint", async () => {
    const { providers, send } = fakes(false);
    const page = await renderPage(TrashPage, providers);
    button(page, "Restore Old plan")?.click();
    await settle();
    expect(send).toHaveBeenCalledWith(
      "POST",
      "/api/v1/trash/d1/restore",
      undefined,
      "could not restore the document",
    );
  });

  it("offers removing for good only to an admin or supervisor", async () => {
    const plain = await renderPage(TrashPage, fakes(false).providers);
    expect(button(plain, "Delete Old plan permanently")).toBeUndefined();
    TestBed.resetTestingModule();
    const admin = await renderPage(TrashPage, fakes(true).providers);
    expect(button(admin, "Delete Old plan permanently")).toBeDefined();
  });
});
