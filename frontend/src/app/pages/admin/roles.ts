import type { BadgeStatus } from "@odinscode/carbide-ng-core";
import type { MessageKey } from "../../i18n/translate";
import { type AdminUser, USER_ROLES, type UserRole } from "./schemas";

export { USER_ROLES, type UserRole };

/** The role name per role, from the catalog. */
export const ROLE_LABELS: Record<UserRole, MessageKey> = {
  admin: "admin.role.admin",
  supervisor: "admin.role.supervisor",
  user1: "admin.role.user1",
  user2: "admin.role.user2",
};

export function isRole(value: string): value is UserRole {
  return USER_ROLES.some((r) => r === value);
}

/**
 * Whether a role's access flows through groups. Admin and supervisor read everything, so a group
 * means nothing for them and the backend takes none; user1 and user2 see only through their
 * groups.
 */
export function roleTakesGroups(role: UserRole): boolean {
  return role === "user1" || role === "user2";
}

/** A person's name for display: "First Last", else the display name, only then the login. */
export function personName(user: AdminUser): string {
  const full = `${user.first_name} ${user.last_name}`.trim();
  if (full !== "") return full;
  if (user.display_name.trim() !== "") return user.display_name;
  return user.login;
}

/** One badge colour per account type, the same everywhere a role is shown. */
export function roleBadge(role: string): BadgeStatus {
  switch (role) {
    case "admin":
      return "negative";
    case "supervisor":
      return "critical";
    case "user1":
      return "info";
    default:
      return "positive";
  }
}
