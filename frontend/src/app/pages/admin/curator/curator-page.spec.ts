import { signal } from "@angular/core";
import { TestBed } from "@angular/core/testing";
import { provideRouter } from "@angular/router";
import { Session } from "../../../api/session";
import { button, renderPage } from "../../../testing/grid";
import { AdminApi } from "../api";
import type { CuratorFinding, CuratorReport } from "../schemas";
import { CuratorPage } from "./curator-page";

const FINDING: CuratorFinding = {
  kind: "too_large",
  severity: "medium",
  document_id: "d1",
  title: "Big handbook",
  detail: { chars: 90000 },
  first_seen_at: "2026-10-01T10:00:00Z",
  last_seen_at: "2026-10-02T10:00:00Z",
  new: false,
};

const report = (findings: CuratorFinding[]): CuratorReport => ({
  enabled: true,
  interval_hours: 24,
  last_run: null,
  last_success: null,
  counts: [],
  muted: 0,
  total: findings.length,
  findings,
  resolved: [],
  mutes: [],
  history: [],
});

describe("CuratorPage", () => {
  afterEach(() => {
    TestBed.resetTestingModule();
    document.body.replaceChildren();
  });

  function render(findings: CuratorFinding[], isAdmin: boolean) {
    const api = {
      curatorReport: async () => report(findings),
      curatorGaps: async () => ({
        enabled: true,
        days: 30,
        weak_distance: 0.5,
        min_searches: 2,
        searches: 0,
        groups: 0,
        candidate_total: 0,
        candidate_next_cursor: "",
        candidates: [],
        decided: [],
      }),
      curatorExportUrl: () => "/export",
    };
    return renderPage(CuratorPage, [
      provideRouter([]),
      { provide: AdminApi, useValue: api },
      { provide: Session, useValue: { isAdmin: signal(isAdmin) } },
    ]);
  }

  it("lists a finding with its title", async () => {
    const page = await render([FINDING], true);
    expect(page.textContent).toContain("Big handbook");
  });

  it("says so when there is nothing to report", async () => {
    const page = await render([], true);
    expect(page.textContent).toContain("Nothing to report.");
  });

  it("offers muting only to an admin", async () => {
    const admin = await render([FINDING], true);
    expect(button(admin, "Mute: Big handbook")).toBeDefined();
    TestBed.resetTestingModule();
    const supervisor = await render([FINDING], false);
    expect(button(supervisor, "Mute: Big handbook")).toBeUndefined();
  });
});
