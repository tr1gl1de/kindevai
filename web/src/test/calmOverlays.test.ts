// @vitest-environment node
// KIN-676 (docs/design/calm-ui.md): tabs and what floats in the calm language. jsdom has no layout, so the stylesheets
// are the contract.
import { readdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { parse, type Rule } from "postcss";

const src = fileURLToPath(new URL("../", import.meta.url));
const read = (f: string) => readFileSync(fileURLToPath(new URL(`../styles/${f}.css`, import.meta.url)), "utf8");
const rules: { selectors: string[]; media: string; decls: Record<string, string> }[] = [];
for (const file of ["tabs", "popovers", "dialog", "toast", "feedback"]) {
  parse(read(file)).walkRules((rule: Rule) => {
    const decls: Record<string, string> = {};
    rule.walkDecls((d) => void (decls[d.prop] = d.value));
    const media = rule.parent?.type === "atrule" && "params" in rule.parent ? String(rule.parent.params) : "";
    rules.push({ selectors: rule.selectors.map((s) => s.replace(/\s+/g, " ")), media, decls });
  });
}
const decl = (selector: string, prop: string, media = "") =>
  rules.filter((r) => r.media === media && r.selectors.includes(selector) && r.decls[prop] !== undefined).at(-1)?.decls[prop];

const PHONE = "(max-width: 767.98px)";

describe("tabs: no full-width line, a thin mark, words in one row (criterion 1)", () => {
  it("draws no line under the row", () => {
    expect([decl(".tab-list", "border-bottom"), decl(".tab-list", "border")]).toEqual([undefined, undefined]);
  });

  it("marks the current tab with a thin bar under its word, and in forced colours too", () => {
    expect(decl(".tab::after", "height")).toBe("var(--hairline)");
    expect(decl(".tab::after", "inset")).toBe("auto var(--space-8) 0");
    expect(decl(".tab::after", "background", "(forced-colors: active)")).toBe("CanvasText");
  });

  it("starts the first word where the page's text starts", () => {
    expect([decl(".tab-list", "margin-inline"), decl(".tab", "padding")]).toEqual(["calc(-1 * var(--space-8))", "var(--control-pad-y) var(--space-8)"]);
    expect(decl(".tab", "min-width")).toBe("var(--control-h)");
  });

  // KIN-686 replaces what KIN-486 decided for a project: its tabs took a second and a third line.
  it("wraps no row of tabs on any page: one that does not fit scrolls", () => {
    const wrapped: string[] = [];
    for (const file of readdirSync(src, { recursive: true, encoding: "utf8" }).filter((f) => f.endsWith(".css") && !f.startsWith("gallery"))) {
      parse(readFileSync(src + file, "utf8")).walkRules(/\.tab-list/, (r) => r.walkDecls("flex-wrap", (d) => void (d.value !== "nowrap" && wrapped.push(`${file}: ${r.selector}`))));
    }
    expect(wrapped).toEqual([]);
  });

  // KIN-686: min-width takes away a flex item's own minimum, so tabs with no room shrank under their words, which lay on
  // one another, and the row never scrolled to the current one.
  it("keeps every tab as wide as its words: a row without room scrolls", () => {
    expect([decl(".tab", "flex"), decl(".tab-list", "overflow-x")]).toEqual(["none", "auto"]);
  });

  it("stacks nothing on a phone: there is no icon to stand over the word", () => {
    expect(rules.filter((r) => r.selectors.some((s) => /\.tab\b/.test(s)) && r.decls["flex-direction"] === "column")).toEqual([]);
  });
});

describe("what floats: one soft shadow, no double frame, more room inside (criterion 2)", () => {
  it.each([".menu", ".popover", ".dialog"])("%s is lifted by its shadow; one token says when its edge shows", (selector) => {
    expect([decl(selector, "border"), decl(selector, "box-shadow")]).toEqual(["1px solid var(--overlay-edge)", "var(--shadow-float)"]);
    expect(rules.filter((r) => r.selectors.some((s) => s.includes(selector)) && r.decls["border-color"] !== undefined)).toEqual([]);
  });

  it("has --overlay-edge transparent in light and a real edge in both dark blocks", () => {
    const values = [...read("tokens").matchAll(/--overlay-edge: ([^;]+);/g)].map((m) => m[1]);
    expect(values).toEqual(["transparent", "var(--border-strong)", "var(--border-strong)"]);
  });

  it("rings the panel softly on every side, so a menu opened upward over a white card has a top edge", () => {
    expect(read("tokens")).toMatch(/--shadow-float:\s*0 0 4px color-mix\(in srgb, var\(--shadow-ink\) 16%, transparent\),/);
  });

  it("draws the quiet button of a dialog's foot in the text colour, so it reads as a button", () => {
    expect(decl(".dialog-actions .button.ghost", "color")).toBe("var(--text)");
  });

  it("gives the menu, the popover, the tooltip and the notice more room, and floating panels the 8 px corner", () => {
    expect(decl(".menu", "padding")).toBe("var(--space-8)");
    expect(decl(".popover", "padding")).toBe("var(--space-16)");
    expect(decl(".popover.combobox-panel", "padding")).toBe("var(--space-8)");
    expect(decl(".tooltip", "padding")).toBe("var(--space-8) var(--space-12)");
    expect(decl(".notice", "padding")).toBe("var(--space-16)");
    for (const s of [".menu", ".popover", ".popover.combobox-panel", ".notice"]) {
      expect([s, decl(s, "border-radius") ?? "var(--radius-lg)"]).toEqual([s, "var(--radius-lg)"]);
    }
  });

  it("gives the dialog wide sides, narrower on a phone", () => {
    expect(decl(".dialog-head", "padding")).toBe("var(--space-24) var(--space-32) var(--space-8)");
    expect(decl(".dialog-body", "padding")).toBe("var(--space-8) var(--space-32) var(--space-32)");
    expect(decl(".dialog-actions", "padding")).toBe("var(--space-12) var(--space-32) var(--space-24)");
    expect(decl(".dialog-body", "padding", PHONE)).toBe("var(--space-8) var(--space-24) calc(var(--space-24) + var(--safe-bottom))");
  });
});
