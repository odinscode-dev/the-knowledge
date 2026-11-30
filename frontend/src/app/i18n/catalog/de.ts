import { adminDe } from "./admin.de";
import { coreDe } from "./core.de";
import { documentDe } from "./document.de";
import type { en } from "./en";
import { errorsDe } from "./errors.de";
import { knowledgeDe } from "./knowledge.de";
import { shellDe } from "./shell.de";

export const de: typeof en = {
  ...coreDe,
  ...knowledgeDe,
  ...documentDe,
  ...adminDe,
  ...errorsDe,
  ...shellDe,
};
