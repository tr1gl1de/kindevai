// @vitest-environment node
// KIN-470 (part of KIN-433, from KIN-431): the radius scale by size. A bigger element gets a bigger radius, a smaller one a
// smaller radius, and a corner inside another is the outer radius less the gap between them (concentric). jsdom has no
// layout, so the stylesheets are the contract; the screenshots are reviewed in the PR.
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

const styles = fileURLToPath(new URL("../styles/", import.meta.url));
const css = (f: string) => readFileSync(`${styles}${f}`, "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
const tokens = css("tokens.css");
const tiers = ["--radius-xs", "--radius-sm", "--radius", "--radius-lg", "--radius-xl"] as const;

/** The px value a block declares for a custom property. */
function px(block: string, name: string): number {
  const m = new RegExp(`${name}:\\s*(\\d+)px`).exec(block);
  if (!m) throw new Error(`${name} is not declared`);
  return Number(m[1]);
}
/** The declarations of the first rule whose selector contains `selector`. */
function rule(file: string, selector: string): string {
  const m = new RegExp(`(?:^|[}\\s])${selector.replace(/[.[\]>]/g, "\\$&")}\\s*\\{([^}]*)\\}`).exec(css(file));
  if (!m) throw new Error(`${selector} not found in ${file}`);
  return m[1]!;
}
const compact = /@media[^{]*\(hover: hover\)[^{]*\{\s*:root:not\(\[data-tg\]\) \[data-density="compact"\],[^{]*\{([^}]*)\}/.exec(tokens)![1]!;

describe("radius scale by size (KIN-470)", () => {
  it("has five tiers that grow with the size of the element", () => {
    const v = tiers.map((t) => px(tokens.split("@media")[0]!, t));
    expect(v).toEqual([...v].sort((a, b) => a - b));
    expect(new Set(v).size).toBe(5);
  });

  it("scales every tier down in compact density, behind the compact gate, and keeps the order", () => {
    const v = tiers.map((t) => px(compact, t));
    const comfy = tiers.map((t) => px(tokens.split("@media")[0]!, t));
    v.forEach((n, i) => expect(n).toBeLessThan(comfy[i]!));
    expect(v).toEqual([...v].sort((a, b) => a - b));
    expect(new Set(v).size).toBe(5);
  });

  it("gives the smallest controls (checkbox, chip) the smallest radius and a dialog the largest", () => {
    expect(rule("controls.css", ".checkbox")).toContain("var(--radius-xs)");
    expect(rule("chips.css", ".chip")).toContain("var(--radius-xs)");
    expect(rule("dialog.css", ".dialog")).toContain("var(--radius-xl)");
  });

  it("makes a card inside a card concentric: the outer radius less the padding, never below the small radius", () => {
    expect(rule("cards.css", ".card .card")).toContain("max(var(--radius-sm), calc(var(--radius-lg) - var(--card-pad)))");
  });

  it("keeps the focus ring inside the tier of its control: a card in rows rings with the small radius", () => {
    expect(rule("cards.css", '[data-density="compact"] .card-rows > .card:focus-visible')).toContain("var(--radius-sm)");
  });
});
