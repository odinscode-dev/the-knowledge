import { Injectable, inject, signal } from "@angular/core";
import { NavigationEnd, Router } from "@angular/router";
import { filter } from "rxjs";
import { KnowledgeApi } from "../pages/knowledge/api";
import { type DocumentFilter, NO_FILTER } from "../pages/knowledge/documentFilter";
import { Session } from "./session";

/**
 * The filters the header counts. Each count is the total of the document list under
 * exactly that filter, across every department the person may see: the same list a click on the
 * count opens, so the number and the list cannot disagree.
 */
export const PENDING_FILTER: DocumentFilter = { ...NO_FILTER, status: "pending" };
/** Drafts an admin or supervisor rejected, awaiting their revision. */
export const REJECTED_FILTER: DocumentFilter = { ...NO_FILTER, status: "rejected" };
export const EXPIRING_FILTER: DocumentFilter = { ...NO_FILTER, validity: "expiring" };
/** What no longer applies: expired or marked invalid. */
export const LAPSED_FILTER: DocumentFilter = { ...NO_FILTER, validity: "lapsed" };

/** How often the counts are fetched again while the page stays open, and on every navigation. */
const REFRESH_MS = 60_000;

/**
 * The figures someone responsible for the knowledge keeps an eye on. `null` while unknown, and
 * always for pending when the person may not approve. A failed count keeps the last known number.
 */
@Injectable({ providedIn: "root" })
export class HeaderCounts {
  private readonly api = inject(KnowledgeApi);
  private readonly session = inject(Session);
  private readonly router = inject(Router);
  private timer: ReturnType<typeof setInterval> | undefined;

  readonly pending = signal<number | null>(null);
  readonly rejected = signal<number | null>(null);
  readonly expiring = signal<number | null>(null);
  readonly lapsed = signal<number | null>(null);

  /** Starts counting; called once by the shell, which stops it when it goes away. */
  start(): () => void {
    void this.refresh();
    this.timer = setInterval(() => void this.refresh(), REFRESH_MS);
    const onVisible = () => {
      if (document.visibilityState === "visible") void this.refresh();
    };
    document.addEventListener("visibilitychange", onVisible);
    const navigations = this.router.events
      .pipe(filter((e) => e instanceof NavigationEnd))
      .subscribe(() => void this.refresh());
    return () => {
      clearInterval(this.timer);
      document.removeEventListener("visibilitychange", onVisible);
      navigations.unsubscribe();
    };
  }

  async refresh(): Promise<void> {
    const count = async (filter: DocumentFilter): Promise<number> =>
      (
        await this.api.documentList({
          departments: [],
          filter,
          sort: "created",
          order: "asc",
          limit: 1,
        })
      ).total;
    const results = await Promise.allSettled([
      this.session.canApprove() ? count(PENDING_FILTER) : Promise.resolve(null),
      count(REJECTED_FILTER),
      count(EXPIRING_FILTER),
      count(LAPSED_FILTER),
    ]);
    const [pending, rejected, expiring, lapsed] = results;
    if (pending.status === "fulfilled") this.pending.set(pending.value);
    if (rejected.status === "fulfilled") this.rejected.set(rejected.value);
    if (expiring.status === "fulfilled") this.expiring.set(expiring.value);
    if (lapsed.status === "fulfilled") this.lapsed.set(lapsed.value);
  }
}
