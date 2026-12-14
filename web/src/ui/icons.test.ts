// @vitest-environment node
// KIN-352: one licensed set, one meaning = one icon.
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import * as icons from "./icons";

const src = fileURLToPath(new URL("../", import.meta.url));
const sources = readdirSync(src, { recursive: true, encoding: "utf8" })
  .map((f) => f.replaceAll("\\", "/"))
  .filter((f) => /\.tsx?$/.test(f) && !/\.(test|d)\.tsx?$/.test(f));
const containing = (re: RegExp) => sources.filter((f) => re.test(readFileSync(join(src, f), "utf8")));

describe("icons", () => {
  it("gives every meaning a shape of its own", () => {
    const seen = new Map<string, string>();
    const shared = Object.entries(icons).flatMap(([name, node]) => {
      const shape = JSON.stringify(node);
      const other = seen.get(shape);
      seen.set(shape, name);
      return other ? [`${other} = ${name}`] : [];
    });
    expect(shared).toEqual([]);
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
