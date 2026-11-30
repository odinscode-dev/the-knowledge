import { adminEs } from "./admin.es";
import { coreEs } from "./core.es";
import { documentEs } from "./document.es";
import type { en } from "./en";
import { errorsEs } from "./errors.es";
import { knowledgeEs } from "./knowledge.es";
import { shellEs } from "./shell.es";

export const es: typeof en = {
  ...coreEs,
  ...knowledgeEs,
  ...documentEs,
  ...adminEs,
  ...errorsEs,
  ...shellEs,
};
