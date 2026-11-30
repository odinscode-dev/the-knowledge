import { provideZonelessChangeDetection, signal } from "@angular/core";
import { TestBed } from "@angular/core/testing";
import { provideRouter, Router } from "@angular/router";
import { RouterTestingHarness } from "@angular/router/testing";
import { Session } from "../../api/session";
import { I18n } from "../../i18n/i18n";
import { giveGridsHeight, settle } from "../../testing/grid";
import type {
  Department,
  DocumentListPage,
  DocumentListQuery,
  DocumentListRow,
  SearchOutcome,
  SearchResult,
} from "./api";
import { KnowledgeApi } from "./api";
import { KnowledgePage } from "./knowledge";

/** Longer than the page's pause before a search (200 ms) and after typing (300 ms). */
const PAUSE_MS = 350;

function wait(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function dept(id: string, name: string): Department {
  return {
    id,
    name,
    description: "",
    system_slug: "",
    status: "approved",
    document_count: 0,
    group_count: 0,
    created_at: "",
    updated_at: "",
  };
}

function hit(documentId: string, title: string): SearchResult {
  return {
    document_id: documentId,
    chunk_index: 0,
    content: `Passage of ${title}`,
    score: 1,
    title,
    approved: true,
    valid: true,
    expired: false,
    graph_status: "ok",
  };
}

/** A promise the test resolves when it wants the answer to arrive. */
interface Pending<T> {
  promise: Promise<T>;
  resolve(value: T): void;
}

function pending<T>(): Pending<T> {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((r) => {
    resolve = r;
  });
  return { promise, resolve };
}

interface SearchCall {
  query: string;
  departments: readonly string[] | undefined;
  signal: AbortSignal | undefined;
  answer: Pending<SearchOutcome>;
}

function row(documentId: string, title: string): DocumentListRow {
  return {
    document_id: documentId,
    title,
    departments: [],
    approved: true,
    rejected: false,
    valid: true,
    expired: false,
    chunk_count: 1,
    created_at: "2026-11-01T10:00:00Z",
    updated_at: "2026-11-01T10:00:00Z",
  };
}

const NO_ROWS: DocumentListPage = { documents: [], total: 0, next_cursor: "" };

/**
 * A KnowledgeApi whose search answers only when the test says so. The list answers with the
 * queued pages in turn (each a page or a pending answer), then with an empty one.
 */
function fakeApi(
  departments: Department[],
  pages: (DocumentListPage | Pending<DocumentListPage>)[] = [],
) {
  const searches: SearchCall[] = [];
  const queue = [...pages];
  const api = {
    departments: vi.fn(async () => departments),
    searchHistory: vi.fn(async () => []),
    search: vi.fn(
      (
        query: string,
        _limit: number,
        scope?: readonly string[],
        _filter?: unknown,
        abort?: AbortSignal,
      ) => {
        const answer = pending<SearchOutcome>();
        searches.push({ query, departments: scope, signal: abort, answer });
        return answer.promise;
      },
    ),
    documentList: vi.fn((_query: DocumentListQuery): Promise<DocumentListPage> => {
      const next = queue.shift() ?? NO_ROWS;
      return "promise" in next ? next.promise : Promise.resolve(next);
    }),
  };
  return { api, searches };
}

async function openPage(url: string, api: object) {
  giveGridsHeight();
  TestBed.configureTestingModule({
    providers: [
      provideZonelessChangeDetection(),
      provideRouter([{ path: "knowledge", component: KnowledgePage }]),
      { provide: KnowledgeApi, useValue: api },
      { provide: Session, useValue: { canApprove: signal(false), name: signal("Ada") } },
    ],
  });
  await TestBed.inject(I18n).use("en");
  const harness = await RouterTestingHarness.create();
  await harness.navigateByUrl(url, KnowledgePage);
  document.body.append(harness.routeNativeElement as HTMLElement);
  await settle();
  return { harness, element: harness.routeNativeElement as HTMLElement };
}

describe("KnowledgePage search", () => {
  afterEach(() => {
    TestBed.resetTestingModule();
    document.body.replaceChildren();
  });

  it("shows only the answer for the current search when answers arrive out of order", async () => {
    const { api, searches } = fakeApi([dept("a", "Alpha"), dept("b", "Beta")]);
    const { element } = await openPage("/knowledge?q=first", api);
    await wait(PAUSE_MS);
    expect(searches.map((s) => s.query)).toEqual(["first"]);

    // The search changes while the first answer is still on its way.
    await TestBed.inject(Router).navigateByUrl("/knowledge?q=second");
    await settle();
    // Within the pause, before the new request even starts, the old answer is already stale.
    expect(searches[0]?.signal?.aborted).toBe(true);
    searches[0]?.answer.resolve({ results: [hit("d1", "Stale result")], truncated: false });
    await settle();
    expect(element.textContent).not.toContain("Stale result");

    await wait(PAUSE_MS);
    expect(searches.map((s) => s.query)).toEqual(["first", "second"]);
    searches[1]?.answer.resolve({ results: [hit("d2", "Fresh result")], truncated: false });
    await settle();
    expect(element.textContent).toContain("Fresh result");
    expect(element.textContent).not.toContain("Stale result");
  });

  it("a late answer for the earlier search does not replace the newer one", async () => {
    const { api, searches } = fakeApi([dept("a", "Alpha")]);
    const { element } = await openPage("/knowledge?q=first", api);
    await wait(PAUSE_MS);
    await TestBed.inject(Router).navigateByUrl("/knowledge?q=second");
    await wait(PAUSE_MS);
    expect(searches).toHaveLength(2);

    // The newer answer comes first, the older one after it.
    searches[1]?.answer.resolve({ results: [hit("d2", "Fresh result")], truncated: false });
    await settle();
    searches[0]?.answer.resolve({ results: [hit("d1", "Stale result")], truncated: false });
    await settle();
    expect(element.textContent).toContain("Fresh result");
    expect(element.textContent).not.toContain("Stale result");
  });

  it("a change of departments drops the answer for the old scope", async () => {
    const { api, searches } = fakeApi([dept("a", "Alpha"), dept("b", "Beta")]);
    const { element } = await openPage("/knowledge?q=report", api);
    await wait(PAUSE_MS);
    expect(searches.at(-1)?.departments).toBeUndefined();

    await TestBed.inject(Router).navigateByUrl("/knowledge?q=report&dept=a");
    await settle();
    searches[0]?.answer.resolve({ results: [hit("d1", "Everywhere")], truncated: false });
    await settle();
    expect(element.textContent).not.toContain("Everywhere");

    await wait(PAUSE_MS);
    expect(searches.at(-1)?.departments).toEqual(["a"]);
    searches.at(-1)?.answer.resolve({ results: [hit("d2", "Only Alpha")], truncated: false });
    await settle();
    expect(element.textContent).toContain("Only Alpha");
  });
});

describe("KnowledgePage address", () => {
  afterEach(() => {
    TestBed.resetTestingModule();
    document.body.replaceChildren();
  });

  it("searches with the text, departments and filters the address names", async () => {
    const { api, searches } = fakeApi([dept("a", "Alpha"), dept("b", "Beta")]);
    await openPage("/knowledge?q=alpha&dept=a&status=pending&attachments=with", api);
    await wait(PAUSE_MS);
    expect(api.search).toHaveBeenLastCalledWith(
      "alpha",
      30,
      ["a"],
      { status: "pending", validity: "", attachments: "with" },
      searches.at(-1)?.signal,
    );
  });

  it("typing moves the address after a pause, and the search follows it", async () => {
    const { api, searches } = fakeApi([dept("a", "Alpha")]);
    const { element } = await openPage("/knowledge", api);
    const field = element.querySelector<HTMLInputElement>('input[name="query"]');
    expect(field).not.toBeNull();
    if (field === null) return;
    field.value = "beta";
    field.dispatchEvent(new Event("input"));
    await settle();
    // Not on every key: the address waits for the pause after typing.
    expect(TestBed.inject(Router).url).toBe("/knowledge");
    await wait(PAUSE_MS);
    await settle();
    expect(TestBed.inject(Router).url).toBe("/knowledge?q=beta");
    await wait(PAUSE_MS);
    expect(searches.map((s) => s.query)).toEqual(["beta"]);
  });

  it("a filter chosen on the page lands in the address", async () => {
    const { api } = fakeApi([dept("a", "Alpha")]);
    const { element } = await openPage("/knowledge", api);
    const status = element.querySelector<HTMLSelectElement>('select[name="status"]');
    if (status === null) throw new Error("no status filter");
    status.value = "rejected";
    status.dispatchEvent(new Event("change"));
    await settle();
    expect(TestBed.inject(Router).url).toBe("/knowledge?status=rejected");
    expect(api.documentList).toHaveBeenLastCalledWith(
      expect.objectContaining({ filter: { status: "rejected", validity: "", attachments: "" } }),
    );
  });

  it("the address going back restores the search field", async () => {
    const { api } = fakeApi([dept("a", "Alpha")]);
    const { element } = await openPage("/knowledge?q=first", api);
    await TestBed.inject(Router).navigateByUrl("/knowledge?q=other");
    await settle();
    expect(element.querySelector<HTMLInputElement>('input[name="query"]')?.value).toBe("other");
  });
});

describe("KnowledgePage department filter", () => {
  afterEach(() => {
    TestBed.resetTestingModule();
    document.body.replaceChildren();
  });

  const DEPTS = [dept("a", "Alpha"), dept("b", "Beta")];

  it("every department ticked lists unscoped", async () => {
    const { api } = fakeApi(DEPTS);
    await openPage("/knowledge?dept=b,a", api);
    expect(api.documentList).toHaveBeenLastCalledWith(expect.objectContaining({ departments: [] }));
  });

  it("an id given twice does not count as every department", async () => {
    const { api } = fakeApi(DEPTS);
    await openPage("/knowledge?dept=a,a", api);
    expect(api.documentList).toHaveBeenLastCalledWith(
      expect.objectContaining({ departments: ["a"] }),
    );
  });

  it("a deleted department's id does not count as a ticked one", async () => {
    const { api, searches } = fakeApi(DEPTS);
    await openPage("/knowledge?q=report&dept=a,gone", api);
    await wait(PAUSE_MS);
    expect(searches.at(-1)?.departments).toEqual(["a"]);
  });

  it("no department ticked shows nothing and asks the server for nothing", async () => {
    const { api } = fakeApi(DEPTS);
    await openPage("/knowledge?dept=", api);
    expect(api.documentList).not.toHaveBeenCalled();
  });

  it("unticking a department in the panel scopes the address to the rest", async () => {
    const { api } = fakeApi(DEPTS);
    const { element } = await openPage("/knowledge", api);
    const trigger = [...element.querySelectorAll("button")].find(
      (b) => b.textContent?.trim() === "all",
    );
    if (trigger === undefined) throw new Error("no department button");
    trigger.click();
    await settle();
    const boxes = [
      ...document.querySelectorAll<HTMLInputElement>('cng-popover input[type="checkbox"]'),
    ];
    expect(boxes).toHaveLength(2);
    expect(boxes.every((b) => b.checked)).toBe(true);
    boxes[1]?.click();
    await settle();
    expect(TestBed.inject(Router).url).toBe("/knowledge?dept=a");
    expect(api.documentList).toHaveBeenLastCalledWith(
      expect.objectContaining({ departments: ["a"] }),
    );
  });
});

describe("KnowledgePage load more", () => {
  afterEach(() => {
    TestBed.resetTestingModule();
    document.body.replaceChildren();
  });

  function loadMore(root: ParentNode): HTMLButtonElement {
    const b = [...root.querySelectorAll("button")].find(
      (x) => x.textContent?.trim() === "Load more",
    );
    if (b === undefined) throw new Error("no load more button");
    return b;
  }

  it("asks for the next page after the cursor and appends it", async () => {
    const first = { documents: [row("d1", "First page doc")], total: 2, next_cursor: "c1" };
    const second = { documents: [row("d2", "Second page doc")], total: 2, next_cursor: "" };
    const { api } = fakeApi([dept("a", "Alpha")], [first, second]);
    const { element } = await openPage("/knowledge", api);
    expect(element.textContent).toContain("First page doc");

    loadMore(element).click();
    await settle();
    expect(api.documentList).toHaveBeenLastCalledWith(expect.objectContaining({ after: "c1" }));
    expect(element.textContent).toContain("First page doc");
    expect(element.textContent).toContain("Second page doc");
    // The last page: nothing more to load.
    expect([...element.querySelectorAll("button")].map((b) => b.textContent?.trim())).not.toContain(
      "Load more",
    );
  });

  it("drops a page that arrives after the sort changed", async () => {
    const first = { documents: [row("d1", "Old order doc")], total: 2, next_cursor: "c1" };
    const late = pending<DocumentListPage>();
    const resorted = { documents: [row("d3", "New order doc")], total: 2, next_cursor: "" };
    const { api } = fakeApi([dept("a", "Alpha")], [first, late, resorted]);
    const { element } = await openPage("/knowledge", api);

    loadMore(element).click();
    await settle();
    await TestBed.inject(Router).navigateByUrl("/knowledge?sort=title&order=asc");
    await settle();
    late.resolve({ documents: [row("d2", "Stale page doc")], total: 2, next_cursor: "" });
    await settle();
    expect(element.textContent).toContain("New order doc");
    expect(element.textContent).not.toContain("Stale page doc");
  });
});
