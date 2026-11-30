import {
  ChangeDetectionStrategy,
  Component,
  computed,
  DestroyRef,
  type ElementRef,
  inject,
  signal,
  viewChild,
} from "@angular/core";
import {
  type ActivatedRouteSnapshot,
  NavigationEnd,
  Router,
  RouterLink,
  RouterOutlet,
} from "@angular/router";
import { Button, Input, Menu, MenuItem } from "@odinscode/carbide-ng-core";
import { Icon, iconHelp } from "@odinscode/carbide-ng-icons";
import {
  type MenuLabels,
  Shell,
  ShellHeader,
  ShellNav,
  ShellUser,
} from "@odinscode/carbide-ng-shell";
import { HeaderCounts } from "../api/header-counts";
import { ShellSettings } from "../api/preferences";
import { Session } from "../api/session";
import { Settings } from "../api/settings";
import { I18n, TranslatePipe } from "../i18n/i18n";
import { DisplayDialog } from "./display-dialog";
import { HandbookOverlay } from "./handbook";
import { HeaderStatus } from "./header-status";
import { LanguageDialog } from "./language-dialog";
import { buildNav, FOOTER, MAIN } from "./nav";
import { SettingsDialog } from "./settings-dialog";

/** Whether the page the router stands on asks to fill the height (`data: { fill: true }`). */
function fills(root: ActivatedRouteSnapshot): boolean {
  let route: ActivatedRouteSnapshot | null = root;
  while (route !== null) {
    if (route.data["fill"] === true) return true;
    route = route.firstChild;
  }
  return false;
}

/** The frame of every page after signing in: Carbide NG shell with the menu of Knowledge. */
@Component({
  selector: "app-layout",
  imports: [
    Button,
    DisplayDialog,
    HandbookOverlay,
    HeaderStatus,
    Icon,
    Input,
    LanguageDialog,
    Menu,
    MenuItem,
    RouterLink,
    RouterOutlet,
    SettingsDialog,
    Shell,
    ShellHeader,
    ShellNav,
    ShellUser,
    TranslatePipe,
  ],
  templateUrl: "./layout.html",
  styleUrl: "./layout.css",
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Layout {
  protected readonly session = inject(Session);
  protected readonly shell = inject(ShellSettings);
  private readonly settings = inject(Settings);
  private readonly i18n = inject(I18n);
  private readonly router = inject(Router);
  private readonly counts = inject(HeaderCounts);
  private readonly searchField = viewChild<ElementRef<HTMLInputElement>>("searchField");

  protected readonly displayOpen = signal(false);
  protected readonly handbookOpen = signal(false);
  protected readonly iconHelp = iconHelp;
  protected readonly languageOpen = signal(false);
  /** A list page fills the shell's height and scrolls its table on its own; every other page scrolls. */
  protected readonly fill = signal(false);
  protected readonly settingsOpen = signal(false);

  protected readonly company = computed(() => this.settings.value()?.company_name || "knowledge");
  protected readonly groups = computed(() => {
    this.i18n.language();
    return buildNav(MAIN, (key) => this.i18n.t(key), {
      session: this.session,
      settings: this.settings.value(),
    });
  });
  protected readonly footer = computed(() => {
    this.i18n.language();
    return buildNav(FOOTER, (key) => this.i18n.t(key), {
      session: this.session,
      settings: this.settings.value(),
    });
  });
  protected readonly menuLabels = computed<MenuLabels>(() => {
    this.i18n.language();
    return {
      open: this.i18n.t("menu.open"),
      close: this.i18n.t("menu.close"),
      collapse: this.i18n.t("menu.collapse"),
      expand: this.i18n.t("menu.expand"),
    };
  });

  constructor() {
    const stop = this.counts.start();
    const follow = () => this.fill.set(fills(this.router.routerState.snapshot.root));
    follow();
    const navigations = this.router.events.subscribe((e) => {
      if (e instanceof NavigationEnd) follow();
    });
    // Ctrl or Cmd + K reaches the search from anywhere.
    const onKey = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        this.searchField()?.nativeElement.focus();
      }
    };
    window.addEventListener("keydown", onKey);
    inject(DestroyRef).onDestroy(() => {
      stop();
      navigations.unsubscribe();
      window.removeEventListener("keydown", onKey);
    });
  }

  /** Enter in the header search shows every result on the search page. */
  protected search(event: Event): void {
    const field = event.target;
    if (!(field instanceof HTMLInputElement)) return;
    const query = field.value.trim();
    if (query === "") return;
    field.value = "";
    void this.router.navigate(["/search"], { queryParams: { q: query } });
  }

  protected logout(): void {
    void this.session.logout();
  }
}
