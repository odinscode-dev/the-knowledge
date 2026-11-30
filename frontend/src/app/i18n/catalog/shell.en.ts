import type { Message } from "./types";

// The frame around every page: menu, user menu, display settings.
export const shellEn = {
  "app.skip": "Skip to content",
  "menu.label": "Main menu",
  "menu.open": "Open menu",
  "menu.close": "Close menu",
  "menu.collapse": "Collapse menu",
  "menu.expand": "Expand menu",
  "user.menu": "Account",

  "display.title": "Display",
  "display.menu": "Display",
  "display.density": "Density",
  "display.density.compact": "Compact",
  "display.density.dense": "Dense",
  "display.density.large": "Large",
  "display.colorScheme": "Colour scheme",
  "display.colorScheme.system": "Follow the system",
  "display.colorScheme.light": "Light",
  "display.colorScheme.dark": "Dark",
  "display.close": "Done",
} satisfies Record<string, Message>;
