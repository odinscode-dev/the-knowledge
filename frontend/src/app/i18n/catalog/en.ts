import { adminEn } from "./admin.en";
import { coreEn } from "./core.en";
import { documentEn } from "./document.en";
import { errorsEn } from "./errors.en";
import { knowledgeEn } from "./knowledge.en";
import { shellEn } from "./shell.en";

// The source catalog: every area's English texts. de.ts and es.ts merge their
// areas the same way and are typed against this object, so a key that is
// missing or extra in another language does not compile.
export const en = { ...coreEn, ...knowledgeEn, ...documentEn, ...adminEn, ...errorsEn, ...shellEn };
