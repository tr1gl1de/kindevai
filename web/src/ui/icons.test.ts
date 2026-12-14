// @vitest-environment node
// KIN-352: one licensed set, one meaning = one icon.
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import sharp from "sharp";
import type { IconNode } from "./Icon";
import * as icons from "./icons";
import * as own from "./ownIcons";

const src = fileURLToPath(new URL("../", import.meta.url));
const sources = readdirSync(src, { recursive: true, encoding: "utf8" })
  .map((f) => f.replaceAll("\\", "/"))
  .filter((f) => /\.tsx?$/.test(f) && !/\.(test|d)\.tsx?$/.test(f));
const containing = (re: RegExp) => sources.filter((f) => re.test(readFileSync(join(src, f), "utf8")));

const svg = (node: IconNode, size: number) =>
  `<svg xmlns="http://www.w3.org/2000/svg" width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="#000" stroke-width="${36 / size}" stroke-linecap="round" stroke-linejoin="round">${node
    .map(([tag, attributes]) => `<${tag} ${Object.entries(attributes).map(([k, v]) => `${k}="${v}"`).join(" ")}/>`)
    .join("")}</svg>`;

/** An icon as a short look catches it: 16 px, blurred, its ink less the mean. */
async function glance(node: IconNode) {
  const ink = [...(await sharp(Buffer.from(svg(node, 16))).flatten({ background: "#fff" }).greyscale().blur(1).raw().toBuffer())].map((v) => 255 - v);
  const mean = ink.reduce((sum, v) => sum + v, 0) / ink.length;
  return ink.map((v) => v - mean);
}
const product = (a: number[], b: number[]) => a.reduce((sum, v, i) => sum + v * b[i]!, 0);
/** 1: the same picture; 0: nothing in common. */
const likeness = (a: number[], b: number[]) => product(a, b) / Math.sqrt(product(a, a) * product(b, b));

const all: Record<string, IconNode> = { ...icons, ...own };

/** Icons that stand next to each other. Two of them above 0.7 take reading to tell apart: the old ban and circle-x had 0.84. */
const neighbours: Record<string, (keyof typeof icons | keyof typeof own)[]> = {
  menu: ["overviewIcon", "inboxIcon", "boardIcon", "tasksIcon", "projectsIcon", "machinesIcon", "ghRunnersIcon", "agentIcon", "settingsIcon"],
  settings: ["setupIcon", "integrationsIcon", "telegramIcon", "usersIcon", "networkIcon", "storageIcon", "maintenanceIcon", "auditIcon"],
  "waiting for you": ["inboxIcon", "decisionsIcon", "blockedIcon", "errorIcon", "queuesIcon"],
  project: ["overviewIcon", "usersIcon", "repositoriesIcon", "trackerIcon", "autonomyIcon", "riskPolicyIcon"],
  machine: ["overviewIcon", "activityIcon", "ghRunnersIcon", "limitsIcon", "storageIcon", "accessIcon"],
  task: ["activityIcon", "planIcon", "stepsIcon", "infoIcon"],
  risk: ["riskNoneIcon", "riskHighIcon", "warningIcon", "priorityHighIcon"],
};

describe("icons", () => {
  // KIN-375: the sections are told apart by shape, with no colour and no label.
  it.each(Object.entries(neighbours))("tells the icons of one row apart at a glance: %s", async (_, names) => {
    const seen = await Promise.all(names.map(async (name) => [name, await glance(all[name]!)] as const));
    const alike = seen.flatMap(([a, x], i) => seen.slice(i + 1).map(([b, y]) => [likeness(x, y), a, b] as const)).filter(([l]) => l > 0.7);
    expect(alike).toEqual([]);
  });

  it("gives every meaning a shape of its own", () => {
    const seen = new Map<string, string>();
    const shared = Object.entries(all).flatMap(([name, node]) => {
      const shape = JSON.stringify(node);
      const other = seen.get(shape);
      seen.set(shape, name);
      return other ? [`${other} = ${name}`] : [];
    });
    expect(shared).toEqual([]);
  });

  // KIN-374: ours and Lucide's read as one set.
  it("draws our own shapes on Lucide's grid: inside its 24 px, with no paint of their own", () => {
    for (const [name, node] of Object.entries<IconNode>(own)) {
      const attributes = node.flatMap(([, a]) => Object.keys(a));
      expect([name, ...attributes.filter((a) => /fill|stroke|style|class/.test(a))]).toEqual([name]);
    }
  });

  it("keeps our own shapes whole: no line is cut at the edge", async () => {
    for (const [name, node] of Object.entries<IconNode>(own)) {
      // The same drawing in a wider frame: nothing of its ink lies outside 24 px.
      const wide = `<svg xmlns="http://www.w3.org/2000/svg" width="280" height="280" viewBox="-2 -2 28 28" fill="none" stroke="#000" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">${svg(node, 24).replace(/^<svg[^>]*>|<\/svg>$/g, "")}</svg>`;
      const { data, info } = await sharp(Buffer.from(wide)).flatten({ background: "#fff" }).greyscale().raw().toBuffer({ resolveWithObject: true });
      const outside = [...data].filter((v, i) => v < 128 && (i % info.width < 20 || i % info.width >= 260 || i < 20 * info.width || i >= 260 * info.width));
      expect([name, outside.length]).toEqual([name, 0]);
    }
  });

  it("takes shapes from Lucide in one place only", () => {
    expect(containing(/from "lucide/)).toEqual(["ui/icons.ts"]);
  });

  it("draws no shape by hand but the brand's, Telegram's and the charts'", () => {
    expect(containing(/<(path|circle|rect|polyline|line|polygon)[\s>]/).sort()).toEqual(
      ["features/telegram/TelegramLoginButton.tsx", "ui/BrandLogo.tsx", "ui/Comb.tsx", "ui/Kibi.tsx", "ui/chart/ColumnChart.tsx", "ui/chart/LineChart.tsx"].filter((f) => sources.includes(f)),
    );
  });

  it("hides no shape in a stylesheet", () => {
    const sheets = readdirSync(src, { recursive: true, encoding: "utf8" }).filter((f) => f.endsWith(".css"));
    expect(sheets.filter((f) => readFileSync(join(src, f), "utf8").includes("data:image/svg"))).toEqual([]);
  });

  it("ships the notice Lucide's licence asks for", () => {
    const root = join(src, "..");
    const licence = readFileSync(join(root, "node_modules/lucide/LICENSE"), "utf8").trim();
    expect(readFileSync(join(root, "public/third-party-licenses.txt"), "utf8")).toContain(licence);
    const { version } = JSON.parse(readFileSync(join(root, "node_modules/lucide/package.json"), "utf8")) as { version: string };
    expect(readFileSync(join(root, "public/third-party-licenses.txt"), "utf8")).toContain(`lucide ${version}\n`);
  });
});
