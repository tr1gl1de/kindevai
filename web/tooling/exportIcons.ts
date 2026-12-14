// KIN-375, KIN-374: the icons of web/src/ui/icons.ts and ownIcons.ts as SVG files, for places that cannot import them: the
// documentation site, a design program, a presentation (docs/brand/icons/svg).
// `node tooling/exportIcons.ts` (from web/) writes them; exportIcons.test.ts fails when a file is out of date.
import { mkdirSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import type { IconNode } from "../src/ui/Icon.tsx";
import * as icons from "../src/ui/icons.ts";
import * as own from "../src/ui/ownIcons.ts";

const root = fileURLToPath(new URL("../../", import.meta.url));
const all: Record<string, IconNode> = { ...icons, ...own };

/**
 * One icon as a file. The paint stands on the group: the documentation's theme sets `fill` on the <svg> itself, which would
 * fill the shapes.
 */
export const svgFile = (node: IconNode): string =>
  `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">${node
    .map(([tag, attributes]) => `<${tag} ${Object.entries(attributes).map(([k, v]) => `${k}="${v}"`).join(" ")}/>`)
    .join("")}</g></svg>\n`;

/** boardIcon -> board, ghRunnersIcon -> gh-runners. */
export const fileName = (name: string): string => `${name.replace(/Icon$/, "").replaceAll(/[A-Z]/g, (c) => `-${c.toLowerCase()}`)}.svg`;

/** The sections the documentation has a page about: the icon beside that page in the site's menu. */
const DOCS = ["agentIcon", "autonomyIcon", "blockedIcon", "boardIcon", "ghRunnersIcon", "integrationsIcon", "machinesIcon", "maintenanceIcon", "networkIcon", "projectsIcon", "tasksIcon", "telegramIcon", "trackerIcon"];

/** Every file this script owns, by its path from the root of the repository. */
export function iconFiles(): Map<string, string> {
  const at = (folder: string, names: string[]) => names.map((name) => [`${folder}/${fileName(name)}`, svgFile(all[name]!)] as const);
  return new Map([...at("docs/site/overrides/.icons/kindevai", DOCS), ...at("docs/brand/icons/svg", Object.keys(all))]);
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  for (const [path, content] of iconFiles()) {
    mkdirSync(dirname(join(root, path)), { recursive: true });
    writeFileSync(join(root, path), content);
  }
}
