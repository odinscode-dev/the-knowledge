import {
  type CngIcon,
  iconBuilding,
  iconDashboard,
  iconGroup,
  iconListChecked,
  iconLocked,
  iconPassword,
  iconScan,
  iconSearch,
  iconSettings,
  iconStethoscope,
  iconTrashCan,
  iconUserMultiple,
} from "@odinscode/carbide-ng-icons";
import type { ShellNavGroup, ShellNavItem } from "@odinscode/carbide-ng-shell";
import type { Session } from "../api/session";
import type { AppSettings } from "../api/settings";
import type { MessageKey } from "../i18n/translate";

/** What decides whether an entry is offered: the account and the installation's settings. */
export interface Who {
  readonly session: Session;
  readonly settings: AppSettings | null;
}

/** One menu entry; `visible` decides from the account whether it is offered at all. */
interface Entry {
  readonly id: string;
  readonly label: MessageKey;
  readonly icon?: CngIcon;
  readonly route?: string;
  readonly visible?: (who: Who) => boolean;
}

interface Group {
  readonly id: string;
  readonly label?: MessageKey;
  readonly icon?: CngIcon;
  readonly entries: readonly Entry[];
}

// The backend enforces the real boundary independently; this only avoids offering a page
// that would just answer 403.
export const MAIN: readonly Group[] = [
  {
    id: "knowledge",
    label: "nav.group.knowledge",
    icon: iconSearch,
    entries: [
      { id: "search", label: "nav.knowledge", icon: iconSearch, route: "/search" },
      { id: "imports", label: "nav.imports", icon: iconScan, route: "/imports" },
      {
        id: "departments",
        label: "nav.departments",
        icon: iconBuilding,
        route: "/departments",
        visible: ({ session }) => session.canManageDepartments(),
      },
      { id: "trash", label: "nav.trash", icon: iconTrashCan, route: "/trash" },
    ],
  },
  {
    id: "admin",
    label: "nav.group.admin",
    icon: iconSettings,
    entries: [
      {
        id: "dashboard",
        label: "nav.dashboard",
        icon: iconDashboard,
        route: "/dashboard",
        visible: ({ session }) => session.canApprove(),
      },
      {
        id: "curator",
        label: "nav.curator",
        icon: iconStethoscope,
        route: "/curator",
        // Until the settings are read the curator counts as on.
        visible: ({ session, settings }) =>
          session.canApprove() && settings?.curator_enabled !== false,
      },
      {
        id: "users",
        label: "nav.users",
        icon: iconUserMultiple,
        route: "/users",
        visible: ({ session }) => session.isAdmin(),
      },
      {
        id: "groups",
        label: "nav.groups",
        icon: iconGroup,
        route: "/groups",
        visible: ({ session }) => session.canManageGroups(),
      },
    ],
  },
];

export const FOOTER: readonly Group[] = [
  {
    id: "account",
    entries: [
      { id: "tasks", label: "nav.tasks", icon: iconListChecked, route: "/tasks" },
      { id: "tokens", label: "nav.tokens", icon: iconPassword, route: "/tokens" },
      { id: "secrets", label: "nav.secrets", icon: iconLocked, route: "/secrets" },
    ],
  },
];

/** The menu for one account, in its language; groups left empty disappear. */
export function buildNav(
  groups: readonly Group[],
  t: (key: MessageKey) => string,
  who: Who,
): ShellNavGroup[] {
  return groups
    .map((g) => ({
      id: g.id,
      ...(g.label ? { label: t(g.label) } : {}),
      ...(g.icon ? { icon: g.icon } : {}),
      items: g.entries
        .filter((e) => e.visible === undefined || e.visible(who))
        .map(
          (e): ShellNavItem => ({
            id: e.id,
            label: t(e.label),
            ...(e.icon ? { icon: e.icon } : {}),
            ...(e.route ? { route: e.route } : {}),
          }),
        ),
    }))
    .filter((g) => g.items.length > 0);
}
