import type { Routes } from "@angular/router";
import { allowed, hasSession, signedIn, signedOut } from "./guards";

// Every page loads when it is opened: the login page does not carry the shell, and the shell
// does not carry the pages.
export const routes: Routes = [
  {
    path: "login",
    loadComponent: () => import("./pages/login/login").then((m) => m.LoginPage),
    canActivate: [signedOut],
  },
  {
    path: "password",
    loadComponent: () => import("./pages/password/password").then((m) => m.PasswordPage),
    canActivate: [hasSession],
  },
  {
    path: "",
    loadComponent: () => import("./layout/layout").then((m) => m.Layout),
    canActivate: [signedIn],
    children: [
      { path: "", pathMatch: "full", redirectTo: "search" },
      {
        path: "search",
        data: { fill: true },
        loadComponent: () => import("./pages/knowledge/knowledge").then((m) => m.KnowledgePage),
      },
      {
        path: "departments",
        data: { fill: true },
        canActivate: [allowed((session) => session.canManageDepartments())],
        loadComponent: () =>
          import("./pages/admin/departments/departments-page").then((m) => m.DepartmentsPage),
      },
      {
        path: "dashboard",
        canActivate: [allowed((session) => session.canApprove())],
        loadComponent: () =>
          import("./pages/admin/dashboard/dashboard-page").then((m) => m.DashboardPage),
      },
      {
        path: "curator",
        canActivate: [allowed((session) => session.canApprove())],
        loadComponent: () =>
          import("./pages/admin/curator/curator-page").then((m) => m.CuratorPage),
      },
      {
        path: "users",
        data: { fill: true },
        canActivate: [allowed((session) => session.isAdmin())],
        loadComponent: () => import("./pages/admin/users/users-page").then((m) => m.UsersPage),
      },
      {
        path: "groups",
        data: { fill: true },
        canActivate: [allowed((session) => session.canManageGroups())],
        loadComponent: () => import("./pages/admin/groups/groups-page").then((m) => m.GroupsPage),
      },
      {
        path: "trash",
        data: { fill: true },
        loadComponent: () => import("./pages/trash/trash-page").then((m) => m.TrashPage),
      },
      {
        path: "tokens",
        data: { fill: true },
        loadComponent: () => import("./pages/tokens/tokens-page").then((m) => m.TokensPage),
      },
      {
        path: "tasks",
        data: { fill: true },
        loadComponent: () => import("./pages/tasks/tasks-page").then((m) => m.TasksPage),
      },
      {
        path: "imports",
        data: { fill: true },
        loadComponent: () => import("./pages/imports/imports-page").then((m) => m.ImportsPage),
      },
      {
        path: "imports/:id",
        data: { fill: true },
        loadComponent: () =>
          import("./pages/imports/import-review-page").then((m) => m.ImportReviewPage),
      },
      {
        path: "secrets",
        data: { fill: true },
        loadComponent: () => import("./pages/secrets/secrets-page").then((m) => m.SecretsPage),
      },
      {
        path: "documents/:id",
        loadComponent: () => import("./pages/document/document-page").then((m) => m.DocumentPage),
      },
      {
        path: "documents/:id/:tab",
        loadComponent: () => import("./pages/document/document-page").then((m) => m.DocumentPage),
      },
    ],
  },
  { path: "**", redirectTo: "" },
];
