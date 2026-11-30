import { TestBed } from "@angular/core/testing";
import { button, renderPage, settle } from "../../../testing/grid";
import { AdminApi } from "../api";
import type { NotificationLogEntry, NotificationsState } from "../schemas";
import { NotificationsPanel } from "./notifications-panel";

const SETTINGS = {
  events: ["backup", "health"],
  approvals_after_hours: 24,
  expiring_within_days: 14,
  digest_weekday: 1,
  digest_hour: 8,
} as const;

const state = (overrides: Partial<NotificationsState>): NotificationsState => ({
  key_available: true,
  webhook: null,
  email: null,
  defaults: { approvals_after_hours: 24, expiring_within_days: 14 },
  limits: { max_approvals_after_hours: 720, max_expiring_within_days: 365 },
  ...overrides,
});

const EMAIL: NotificationsState["email"] = {
  host: "smtp.example.org",
  port: 587,
  security: "starttls",
  username: "tk",
  from: "tk@example.org",
  to: ["a@example.org", "b@example.org"],
  has_password: true,
  enabled: true,
  settings: { ...SETTINGS, events: ["backup", "health"] },
  updated_at: "2026-11-11T10:00:00Z",
};

const ENTRY = (channel: "webhook" | "email"): NotificationLogEntry => ({
  at: "2026-11-11T10:00:00Z",
  channel,
  event: "backup",
  state: "firing",
  ok: true,
});

describe("NotificationsPanel", () => {
  afterEach(() => {
    TestBed.resetTestingModule();
    document.body.replaceChildren();
  });

  function fakes(current: NotificationsState, entries: NotificationLogEntry[] = []) {
    const sendTestEmail = vi.fn(async () => ({ ok: true }));
    const sendTestNotification = vi.fn(async () => ({ ok: true, status: 200 }));
    const api = {
      notifications: vi.fn(async () => current),
      notificationLog: vi.fn(async () => entries),
      sendTestEmail,
      sendTestNotification,
    };
    return {
      sendTestEmail,
      sendTestNotification,
      providers: [{ provide: AdminApi, useValue: api }],
    };
  }

  it("shows both channels, each with its own state", async () => {
    const page = await renderPage(NotificationsPanel, fakes(state({ email: EMAIL })).providers);
    expect(page.textContent).toContain("smtp.example.org:587");
    expect(page.textContent).toContain("tk@example.org");
    expect(page.textContent).toContain("2 recipients");
    expect(page.textContent).toContain("Not set up");
  });

  it("offers a test only for a channel that is set up, and sends it to that channel", async () => {
    const { providers, sendTestEmail, sendTestNotification } = fakes(state({ email: EMAIL }));
    const page = await renderPage(NotificationsPanel, providers);
    const tests = [...page.querySelectorAll("button")].filter(
      (b) => b.textContent?.trim() === "Send test message",
    );
    expect(tests).toHaveLength(1);
    tests[0]?.click();
    await settle();
    expect(sendTestEmail).toHaveBeenCalledTimes(1);
    expect(sendTestNotification).not.toHaveBeenCalled();
    expect(button(page, "Set up")).toBeDefined();
  });

  it("names the channel of every message in the log", async () => {
    const page = await renderPage(
      NotificationsPanel,
      fakes(state({ email: EMAIL }), [ENTRY("email"), ENTRY("webhook")]).providers,
    );
    expect(page.textContent).toContain("E-mail");
    expect(page.textContent).toContain("Webhook");
  });
});
