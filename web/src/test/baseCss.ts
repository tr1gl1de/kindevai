import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

// A string URL, not new URL(): jsdom replaces the URL global, which fileURLToPath rejects.
const src = join(dirname(fileURLToPath(import.meta.url)), "..");

/** KIN-269: the parts of the base stylesheet in cascade order, as styles.css imports them. */
export const baseParts = [...readFileSync(`${src}/styles.css`, "utf8").matchAll(/^@import "\.\/(styles\/[\w-]+\.css)";$/gm)].map((m) => m[1]!);

/** The base stylesheet as the browser gets it: its parts joined in cascade order. */
export const baseCss = (): string => baseParts.map((f) => readFileSync(`${src}/${f}`, "utf8")).join("\n");
