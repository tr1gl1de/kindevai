// @vitest-environment node
// KIN-675 (epic KIN-671, docs/design/calm-ui.md): states and data stop shouting. A contract over the sheets of badges,
// tags, chips, tables, data lists, meters and charts; jsdom has no layout, so the stylesheets are what is asserted.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { parse, type Rule } from "postcss";
import { baseCss } from "./baseCss";

const src = fileURLToPath(new URL("../", import.meta.url));
const all: { selectors: string[]; media: string; decls: Record<string, string> }[] = [];
parse(baseCss()).walkRules((rule: Rule) => {
  const decls: Record<string, string> = {};
  rule.walkDecls((d) => void (decls[d.prop] = d.value));
  const media = rule.parent?.type === "atrule" && "params" in rule.parent ? String(rule.parent.params) : "";
  all.push({ selectors: rule.selectors.map((s) => s.replace(/\s+/g, " ")), media, decls });
});
/** What the last rule with exactly this selector says of `prop`, outside any media query. */
const decl = (selector: string, prop: string) =>
  all.filter((r) => r.media === "" && r.selectors.includes(selector) && r.decls[prop] !== undefined).at(-1)?.decls[prop];
const fill = (selector: string) => decl(selector, "background") ?? decl(selector, "background-color");
/** Every declaration of these properties under this selector. */
const lines = (selector: string) =>
  all.filter((r) => r.selectors.includes(selector)).flatMap((r) => Object.entries(r.decls).filter(([p, v]) => /^border(-top|-bottom|-block|-color)?(-width|-style|-color)?$/.test(p) && !/^0|transparent/.test(v)));

describe("criterion 1: a neutral or good state is an icon and words", () => {
  it.each([".badge", ".tone-info", ".tone-success"])("%s has no fill and no frame", (s) => {
    expect([fill(s), lines(s)]).toEqual([undefined, []]);
  });

  it("writes a plain state muted, without padding of a box", () => {
    expect([decl(".badge", "color"), decl(".badge", "padding"), decl(".badge", "font-weight")]).toEqual(["var(--muted)", "0", "var(--weight-text)"]);
  });

  it.each([".tone-warning", ".tone-danger"])("%s is tinted, its words in the text colour", (s) => {
    expect(fill(s)).toBeDefined();
    expect(decl(s, "color")).toMatch(/var\(--(warn-)?text\)/);
    expect(decl(s, "padding-inline")).toBe("var(--space-8)");
  });

  // KIN-686: the same state was framed on one screen and not on the next.
  it.each([".level-badge.level-warning", ".level-badge.level-high", ".approval-pending", ".warn-surface"])("%s adds no frame to a stamp", (s) => {
    expect(lines(s)).toEqual([]);
  });

  it("fills no risk level that has no tone: the ground lay tight on its two letters (KIN-686)", () => {
    expect(all.filter((r) => r.selectors.some((s) => /\.risk-L\d/.test(s)))).toEqual([]);
  });

  it.each(["info", "success", "warning", "danger"])("the icon of tone %s keeps its colour", (tone) => {
    expect(decl(`.tone-${tone} .badge-icon`, "color")).toBeDefined();
  });
});

describe("badges beside other uses (review of #747)", () => {
  // A count is a figure of its own, not a badge (KIN-678).
  it("gives every badge one height, tinted or not", () => {
    expect(decl(".badge", "min-height")).toBe("calc(var(--leading-compact) + var(--space-4))");
  });

  it("does not add a margin to tags their container already spaces", () => {
    expect(decl(".tag + .tag", "margin-inline-start")).toBeUndefined();
    expect(decl(":not(.tags) > .tag + .tag", "margin-inline-start")).toBe("var(--space-8)");
  });

  it("gives the rows of a compact table room, as no line parts them", () => {
    const sheet = readFileSync(join(src, "features/runners/runners.css"), "utf8");
    const paddings: string[] = [];
    parse(sheet).walkRules((r) => {
      if (r.selectors.includes("table.compact td")) r.walkDecls(/^padding/, (d) => void paddings.push(d.value));
    });
    expect(paddings).toEqual(["var(--space-8) var(--space-8) var(--space-8) 0"]);
  });
});

describe("criterion 2: tables and lists are parted by air", () => {
  it("draws no line between the rows of a table, one whisper under its header", () => {
    expect([lines("td"), lines("th")]).toEqual([[], []]);
    expect(decl("thead th", "border-bottom")).toBe("1px solid var(--border)");
    expect(decl("td", "padding")).toBe("var(--row-pad) var(--space-8)");
  });

  it("draws no line around or between the rows of a data list", () => {
    expect([lines(".data-list"), lines(".data-list-row")]).toEqual([[], []]);
  });

  it("sets a table's header in ordinary case, 12 px and muted", () => {
    expect(["font-size", "line-height", "color", "font-weight", "text-transform"].map((p) => decl("thead th", p))).toEqual([
      "var(--size-caption)", "var(--leading-caption)", "var(--muted)", "var(--weight-label)", undefined,
    ]);
    expect(decl(".sort-button", "font-weight")).toBe("inherit");
  });

  it("says a row's meta in one muted line of 12 px", () => {
    expect([decl(".data-list-line", "font-size"), decl(".data-list-line", "line-height")]).toEqual(["var(--size-caption)", "var(--leading-caption)"]);
    expect([decl(".data-list-facts", "height"), decl(".data-list-facts", "overflow")]).toEqual(["var(--list-line)", "hidden"]);
    expect([decl("td.cell-main .cell-value > .muted", "font-size")]).toEqual(["var(--size-caption)"]);
  });

  it("puts a row's details in a well, not a frame", () => {
    expect([fill(".row-details"), lines(".row-details"), decl(".row-details", "box-shadow")]).toEqual(["var(--well)", [], undefined]);
  });
});

describe("criterion 3: meters and charts are thin, tags and chips have no frame", () => {
  it("draws every meter 4 px high, a planned one 6 px for its hatching", () => {
    expect(decl(".meter-track", "height")).toBe("var(--space-4)");
    expect([decl(".meter-compact .meter-track", "height"), decl(".meter-mini .meter-track", "height")]).toEqual([undefined, undefined]);
    expect(decl(".meter-planned .meter-track", "height")).toBe("6px");
  });

  it("says a meter's figure quietly", () => {
    expect(decl(".meter-value", "color")).toBe("var(--muted)");
  });

  it("gives a line chart its baseline alone, no left axis", () => {
    const line = '.chart[data-kind="line"] .chart-plot';
    expect([decl(line, "border-left"), decl(line, "border-bottom")]).toEqual([undefined, "1px solid var(--border-strong)"]);
  });

  it("floats the chart's tooltip as every floating layer does", () => {
    expect([decl(".chart-tooltip", "border"), decl(".chart-tooltip", "box-shadow")]).toEqual(["1px solid var(--float-edge)", "var(--shadow-float)"]);
  });

  it("gives a tag no pill, frame or fill", () => {
    expect([fill(".tag"), lines(".tag"), decl(".tag", "border-radius"), decl(".tag", "padding")]).toEqual([undefined, [], undefined, undefined]);
  });

  it("keeps a chip in its well without a frame, a missing one tinted as needing a person", () => {
    expect([fill(".chip"), lines(".chip"), lines(".chip-missing")]).toEqual(["var(--well)", [], []]);
    expect([fill(".chip-missing"), decl(".chip-missing", "color"), decl(".chip-missing .chip-icon", "color")]).toEqual([
      "var(--warn-tint)", "var(--warn-text)", "var(--warn-border)",
    ]);
  });
});

it("keeps every radius of these sheets on the scale, round only for dots, bars and marks", () => {
  const round = ["badges", "chips", "tables", "data-table", "meter", "chart"].flatMap((f) => {
    const out: string[] = [];
    parse(readFileSync(join(src, `styles/${f}.css`), "utf8")).walkDecls("border-radius", (d) => void (d.value === "var(--radius-full)" && out.push((d.parent as Rule).selector)));
    return out;
  });
  expect(round.filter((s) => !/dot|meter-track/.test(s))).toEqual([]);
});
