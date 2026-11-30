import { vi } from "vitest";

// jsdom has no HTMLDialogElement.showModal()/close() yet. This stands in only where they are
// missing: it toggles `open` and fires `close` like a browser. Top layer, focus trap and the
// backdrop are checked in Storybook, not here.
if (typeof HTMLDialogElement !== "undefined" && !("showModal" in HTMLDialogElement.prototype)) {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: {
      value(this: HTMLDialogElement) {
        this.setAttribute("open", "");
      },
    },
    show: {
      value(this: HTMLDialogElement) {
        this.setAttribute("open", "");
      },
    },
    close: {
      value(this: HTMLDialogElement) {
        if (!this.hasAttribute("open")) return;
        this.removeAttribute("open");
        this.dispatchEvent(new Event("close"));
      },
    },
  });
}

// Tests that boot the whole app compile the shell and its pages first; in a full run all
// workers do that at once and such a test takes 3 to 4.5 s (under 1 s alone). The default of 5 s would then fail at random; this limit leaves room.
vi.setConfig({ testTimeout: 15_000 });
