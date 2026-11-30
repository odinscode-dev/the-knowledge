import {
  ApplicationRef,
  type EnvironmentProviders,
  type Provider,
  provideZonelessChangeDetection,
  type Type,
} from "@angular/core";
import { TestBed } from "@angular/core/testing";
import { I18n } from "../i18n/i18n";
import type { Language } from "../i18n/languages";

/** jsdom lays nothing out; without a height the data grid's virtual scroll renders no rows. */
export function giveGridsHeight(): void {
  Object.defineProperty(HTMLElement.prototype, "clientHeight", {
    configurable: true,
    get: () => 600,
  });
}

/** Until the page's loads and the grid's first render have settled. */
export async function settle(): Promise<void> {
  for (let round = 0; round < 5; round++) {
    await new Promise((resolve) => setTimeout(resolve));
    TestBed.inject(ApplicationRef).tick();
  }
}

/** Renders a page in the given language and returns its element once it has settled. */
export async function renderPage(
  page: Type<unknown>,
  providers: (Provider | EnvironmentProviders)[],
  language: Language = "en",
): Promise<HTMLElement> {
  giveGridsHeight();
  TestBed.configureTestingModule({ providers: [provideZonelessChangeDetection(), ...providers] });
  await TestBed.inject(I18n).use(language);
  const fixture = TestBed.createComponent(page);
  document.body.append(fixture.nativeElement);
  await settle();
  return fixture.nativeElement;
}

/** The button with exactly this accessible name (aria-label first, else its text). */
export function button(root: ParentNode, name: string): HTMLButtonElement | undefined {
  return [...root.querySelectorAll("button")].find((b) => accessibleName(b) === name);
}

export function accessibleName(b: HTMLButtonElement): string {
  return (b.getAttribute("aria-label") ?? b.textContent ?? "").trim();
}
