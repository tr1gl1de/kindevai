// @vitest-environment node
// KIN-673: calm actions and fields (docs/design/calm-ui.md), read from the cascade. Contrast is in contrast.test.ts.
import { parse, type Rule } from "postcss";
import { baseCss } from "./baseCss";

const all: { selectors: string[]; media: string; decls: Record<string, string> }[] = [];
parse(baseCss()).walkRules((rule: Rule) => {
  const decls: Record<string, string> = {};
  rule.walkDecls((d) => void (decls[d.prop] = d.value));
  const media = rule.parent?.type === "atrule" && "params" in rule.parent ? String(rule.parent.params) : "";
  all.push({ selectors: rule.selectors.map((s) => s.replace(/\s+/g, " ")), media, decls });
});
const decl = (selector: string, prop: string, media = "") =>
  all.filter((r) => r.media === media && r.selectors.includes(selector) && r.decls[prop] !== undefined).at(-1)?.decls[prop];

describe("quiet actions (criterion 1)", () => {
  it("draws no lip and no sinking key: a press is a veil", () => {
    expect(all.filter((r) => r.selectors.some((s) => s.startsWith(".button")) && /--(shadow-)?lip/.test(Object.values(r.decls).join(" ")))).toEqual([]);
    expect(decl(".button:active:not(:disabled)", "transform")).toBeUndefined();
    expect(decl(".button:active:not(:disabled)", "background-image")).toContain("var(--state-press)");
  });

  it("still answers a press where a later background would take the veil away: primary, danger confirm, a switch that is on", () => {
    for (const sel of [".button.primary:active:not(:disabled)", ".dialog-actions .button.danger:active:not(:disabled)", '.button-track > .button.ghost[aria-pressed="true"]:active'])
      expect(decl(sel, "background-image")).toContain("var(--state-press)");
  });

  it("keeps Honey for the primary button alone", () => {
    const honey = all.filter((r) => /var\(--primary(-hover)?\)/.test(`${r.decls.background} ${r.decls["background-color"]}`));
    const controls = honey.flatMap((r) => r.selectors).filter((s) => /button|switch|segment|slider|checkbox|radio/.test(s));
    expect(controls.every((s) => s.startsWith(".button.primary"))).toBe(true);
  });

  it("writes a ghost as quiet text that wakes under the pointer, an icon alone too", () => {
    expect(decl(".button.ghost", "color")).toBe("var(--muted)");
    expect(decl(".button.ghost:hover:not(:disabled)", "color")).toBe("var(--text)");
    expect(decl(".button.ghost.icon-button", "color")).toBeUndefined();
  });

  it("sets the header's switches side by side without a track, what is on told by a thin ring", () => {
    expect(decl(".button-track", "background")).toBeUndefined();
    const on = '.button-track > .button.ghost[aria-pressed="true"]';
    expect(decl(on, "box-shadow")).toBe("inset 0 0 0 1px var(--field-edge)");
    expect(decl('.button[aria-pressed="true"]', "box-shadow")).toBe("inset 0 0 0 1px var(--field-edge)");
  });
});

describe("fields and choices (criterion 2)", () => {
  it("keeps the height of a field and a button, and the sign of an error", () => {
    expect(decl("input", "min-height")).toBe("var(--control-h)");
    expect(decl(".button", "min-height")).toBe("var(--control-h)");
    expect(decl('select[aria-invalid="true"]', "box-shadow")).toBe("inset 0 0 0 1px var(--danger)");
    expect(decl("input:where(:not([type=\"checkbox\"], [type=\"radio\"], [type=\"range\"], [type=\"file\"])):focus", "border-color")).toBe("var(--focus)");
  });

  it("draws a checkbox and a radio with the same thin edge as a field", () => {
    expect(decl(":is(.checkbox, .radio, .switch-track)", "border")).toBe("var(--control-border) solid var(--field-edge)");
  });

  it("fills a switch that is on like a checkbox, not with Honey", () => {
    expect(decl('.switch-track[data-state="checked"]', "background")).toBe("var(--control)");
    expect(decl('.switch-thumb[data-state="checked"]', "background")).toBe("var(--surface)");
  });

  it("thins the slider's track and keeps its row a full control high", () => {
    expect(decl(".slider", "--slider-track")).toBe("var(--space-4)");
    expect(decl(".slider-track > input", "min-height")).toBe("var(--control-h)");
  });

  it("labels the filters in small quiet words", () => {
    expect(decl(".filter-bar .field > label", "color")).toBe("var(--muted)");
    expect(decl(".filter-bar .field > label", "font-size")).toBe("var(--size-caption)");
  });
});

describe("hints and segments (criterion 3)", () => {
  it("writes a field's hint as a muted line of meta text", () => {
    expect([decl(".field-hint", "font-size"), decl(".field-hint", "line-height"), decl(".field-hint", "color")]).toEqual([
      "var(--size-caption)",
      "var(--leading-caption)",
      "var(--muted)",
    ]);
  });

  it("lays the segments on a faint well with tight places, a control high", () => {
    expect(decl(".segments", "background")).toBe("var(--well)");
    expect(decl(".segments label", "padding")).toBe("0 var(--space-12)");
    expect(decl(".segments label", "min-height")).toBe("var(--control-h)");
  });
});
