// @vitest-environment node
import { readdirSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import { iconFiles } from "./exportIcons.ts";

const root = fileURLToPath(new URL("../../", import.meta.url));

describe("the icons as files", () => {
  const files = iconFiles();

  it("are the ones the app draws: run `node tooling/exportIcons.ts` after a change", () => {
    for (const [path, content] of files) expect(readFileSync(join(root, path), "utf8"), path).toBe(content);
  });

  it("leave no file of an icon that is gone", () => {
    for (const folder of new Set([...files.keys()].map((p) => dirname(p)))) {
      const svgs = readdirSync(join(root, folder)).filter((f) => f.endsWith(".svg"));
      expect(svgs.filter((f) => !files.has(`${folder}/${f}`)), folder).toEqual([]);
    }
  });

  it("stand beside the same pages of the documentation in both languages", () => {
    const content = join(root, "docs/site/content");
    const icon = (file: string) => /^---\nicon: kindevai\/(\S+)\n---\n/.exec(readFileSync(join(content, file), "utf8"))?.[1];
    const pages = readdirSync(content).filter((f) => f.endsWith(".md") && !f.endsWith(".ru.md"));
    expect(pages.map((f) => [f, icon(f.replace(".md", ".ru.md"))])).toEqual(pages.map((f) => [f, icon(f)]));
    const used = pages.flatMap((f) => icon(f) ?? []).map((name) => `docs/site/overrides/.icons/kindevai/${name}.svg`);
    expect(used.sort()).toEqual([...files.keys()].filter((f) => f.startsWith("docs/site/")).sort());
  });
});
