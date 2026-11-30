import { ChangeDetectionStrategy, Component, computed, input } from "@angular/core";

/**
 * The words of a search as the backend reads them: split on whitespace, at most eight of them.
 */
export function searchTerms(query: string): string[] {
  return query
    .split(/\s+/)
    .filter((w) => w !== "")
    .slice(0, 8);
}

interface Piece {
  readonly text: string;
  readonly hit: boolean;
}

/**
 * The pieces of `text`, with every occurrence of any term marked, ignoring case. Plain string
 * matching, so characters that mean something in a pattern (. * % _) mean themselves.
 */
export function markPieces(text: string, query: string): Piece[] {
  const terms = searchTerms(query);
  if (terms.length === 0 || text === "") return [{ text, hit: false }];
  const lower = text.toLowerCase();
  const hit = new Array<boolean>(text.length).fill(false);
  for (const term of terms) {
    const needle = term.toLowerCase();
    for (let at = lower.indexOf(needle); at !== -1; at = lower.indexOf(needle, at + 1)) {
      for (let i = at; i < at + needle.length && i < hit.length; i++) hit[i] = true;
    }
  }
  const pieces: Piece[] = [];
  let start = 0;
  for (let i = 1; i <= text.length; i++) {
    if (i === text.length || hit[i] !== hit[start]) {
      pieces.push({ text: text.slice(start, i), hit: hit[start] === true });
      start = i;
    }
  }
  return pieces;
}

/** A text with the words of a search marked. */
@Component({
  selector: "app-marked",
  template: `@for (piece of pieces(); track $index) {@if (piece.hit) {<mark>{{ piece.text }}</mark>} @else {{{ piece.text }}}}`,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class MarkedText {
  readonly text = input.required<string>();
  readonly query = input("");

  protected readonly pieces = computed(() => markPieces(this.text(), this.query()));
}
