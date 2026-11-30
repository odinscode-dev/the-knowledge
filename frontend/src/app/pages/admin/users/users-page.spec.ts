import { signal } from "@angular/core";
import { TestBed } from "@angular/core/testing";
import { Session } from "../../../api/session";
import type { Language } from "../../../i18n/languages";
import { accessibleName, renderPage, settle } from "../../../testing/grid";
import { KnowledgeApi } from "../../knowledge/api";
import { AdminApi } from "../api";
import type { AdminUser } from "../schemas";
import { UsersPage } from "./users-page";

const person = (id: string, first: string, role: AdminUser["role"]): AdminUser => ({
  user_id: id,
  login: first.toLowerCase(),
  display_name: first,
  first_name: first,
  last_name: "Test",
  role,
  group_ids: ["g1"],
  group_names: ["Team"],
  must_change_password: false,
});
const ME = person("me", "Ada", "admin");
const OTHER = person("u2", "Grace", "user1");

describe("UsersPage", () => {
  afterEach(() => {
    TestBed.resetTestingModule();
    document.body.replaceChildren();
  });

  function setup(language: Language = "en") {
    const updateUser = vi.fn(async () => undefined);
    const admin = { users: vi.fn(async () => [ME, OTHER]), updateUser };
    return {
      updateUser,
      render: () =>
        renderPage(
          UsersPage,
          [
            { provide: AdminApi, useValue: admin },
            { provide: KnowledgeApi, useValue: { writableGroups: async () => [] } },
            { provide: Session, useValue: { profile: signal({ user_id: "me" }) } },
          ],
          language,
        ),
    };
  }

  function pick(page: HTMLElement, role: string): void {
    const select = page.querySelector(".cng-grid-cell select");
    if (!(select instanceof HTMLSelectElement)) throw new Error("no role menu");
    select.value = role;
    select.dispatchEvent(new Event("change"));
  }

  function dialogButton(text: string): HTMLButtonElement | undefined {
    return [...document.querySelectorAll("dialog[open] button")]
      .filter((b) => b instanceof HTMLButtonElement)
      .find((b) => b.textContent?.trim() === text);
  }

  it("offers the role of the signed-in admin as plain text, not as a menu", async () => {
    const page = await setup().render();
    const menus = page.querySelectorAll(".cng-grid-cell select");
    expect(menus.length).toBe(1);
    expect(menus[0]?.getAttribute("aria-label")).toContain("Grace");
  });

  it("changes the role only after the dialog is confirmed", async () => {
    const { render, updateUser } = setup();
    const page = await render();
    pick(page, "supervisor");
    await settle();
    expect(updateUser).not.toHaveBeenCalled();
    const open = document.querySelector("dialog[open]");
    const confirm = [...(open?.querySelectorAll("button") ?? [])].at(-1);
    confirm?.click();
    await settle();
    expect(updateUser).toHaveBeenCalledWith(
      "u2",
      expect.objectContaining({ role: "supervisor", groupIds: [] }),
    );
  });

  it("saves nothing when the dialog is cancelled", async () => {
    const { render, updateUser } = setup();
    const page = await render();
    pick(page, "supervisor");
    await settle();
    dialogButton("Cancel")?.click();
    await settle();
    expect(updateUser).not.toHaveBeenCalled();
  });

  it.each<Language>(["de", "en", "es"])(
    "names every row action with its row in %s, none twice",
    async (language) => {
      const page = await setup(language).render();
      const names = [...page.querySelectorAll(".cng-grid-cell button")]
        .filter((b) => b instanceof HTMLButtonElement)
        .map(accessibleName);
      expect(names.length).toBeGreaterThan(0);
      expect(names.every((n) => n.includes("Ada") || n.includes("Grace"))).toBe(true);
      expect(new Set(names).size).toBe(names.length);
    },
  );
});
