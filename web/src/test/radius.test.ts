// @vitest-environment node
// KIN-470 (part of KIN-433, from KIN-431): the radius scale by size. A bigger element gets a bigger radius, a smaller one a
// smaller radius, and a corner inside another is the outer radius less the gap between them (concentric). jsdom has no
// layout, so the stylesheets are the contract; the screenshots are reviewed in the PR.
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

const styles = fileURLToPath(new URL("../styles/", import.meta.url));
const css = (f: string) => readFileSync(`${styles}${f}`, "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
const tokens = css("tokens.css");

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
const PILL = /^var\(--radius-full\)$/;

describe("radius scale by size (KIN-470, KIN-672)", () => {
  it("has four modest steps that grow with the element: 4, 6, 8, 12", () => {
    expect(["--radius-sm", "--radius", "--radius-lg", "--radius-xl"].map((t) => px(tokens, t))).toEqual([4, 6, 8, 12]);
    expect(tokens).toMatch(/--radius-xs: var\(--radius-sm\);/);
  });

  it("is one scale: no density or width changes it", () => {
    expect(tokens.match(/--radius(-xs|-sm|-lg|-xl)?:/g)).toHaveLength(5);
  });

  it("makes no button, field or card a pill", () => {
    for (const role of ["--radius-action", "--radius-field", "--radius-surface"]) {
      const value = new RegExp(`${role}: ([^;]+);`).exec(tokens)![1]!;
      expect([role, PILL.test(value)]).toEqual([role, false]);
    }
  });

  it("gives the smallest controls (checkbox, chip) the smallest radius and a dialog the largest", () => {
    expect(rule("controls.css", ".checkbox")).toContain("var(--radius-xs)");
    expect(rule("chips.css", ".chip")).toContain("var(--radius-xs)");
    expect(rule("dialog.css", ".dialog")).toContain("var(--radius-xl)");
  });

  it("gives a card inside a card the small tier: --radius-lg less --card-pad is under 0, so that is the floor", () => {
    expect(rule("cards.css", ".card :where\\(.card:not\\(.warn, .secret\\)\\)")).toContain("border-radius: var(--radius-sm)");
  });

  it("keeps the composer's inner corners concentric: --radius-xl less the composer padding (--space-8)", () => {
    const composer = rule("chat.css", ".composer");
    expect(composer).toContain("border-radius: var(--radius-xl)");
    expect(composer).toContain("padding: var(--space-8)");
    expect(rule("chat.css", ".composer-text")).toContain("calc(var(--radius-xl) - var(--space-8))");
    expect(rule("chat.css", ".composer-send")).toContain("calc(var(--radius-xl) - var(--space-8))");
  });

  it("keeps the focus ring inside the tier of its control: a card in rows rings with the small radius", () => {
    expect(rule("cards.css", '[data-density="compact"] .card-rows > .card:focus-visible')).toContain("var(--radius-sm)");
  });
});
