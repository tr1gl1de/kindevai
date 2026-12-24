// @vitest-environment node
// KIN-567: the design direction (docs/brand/components.md, "Direction") as a contract over every stylesheet: who may set the
// main colour, what tells selected from hovered, and the roles of radius and text. The contrast of the mixes is computed in
// contrast.test.ts; jsdom has no layout, so the rendered result is looked at in the screenshots.
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { parse, type Rule } from "postcss";
import { baseCss } from "./baseCss";

const src = fileURLToPath(new URL("../", import.meta.url));
const files = (readdirSync(src, { recursive: true }) as string[]).map((f) => f.replaceAll("\\", "/"));
const read = (f: string) => readFileSync(join(src, f), "utf8");
const css = `${baseCss()}\n${read("features/workbench/workbench.css")}`;

const COMPACT = "(hover: hover) and (pointer: fine) and (not (any-pointer: coarse))";
const all: { selectors: string[]; media: string; decls: Record<string, string> }[] = [];
parse(css).walkRules((rule: Rule) => {
  const decls: Record<string, string> = {};
  rule.walkDecls((d) => void (decls[d.prop] = d.value));
  const media = rule.parent?.type === "atrule" && "params" in rule.parent ? String(rule.parent.params) : "";
  all.push({ selectors: rule.selectors.map((s) => s.replace(/\s+/g, " ")), media, decls });
});
/** What the last rule with exactly this selector says of `prop`. */
const decl = (selector: string, prop: string, media = "") =>
  all.filter((r) => r.media === media && r.selectors.includes(selector) && r.decls[prop] !== undefined).at(-1)?.decls[prop];
const compact = all.find((r) => r.media === COMPACT && r.decls["--control-h"] !== undefined)!.decls;

describe("one main button (criterion 2)", () => {
  it("sets --primary* in tokens.css and nowhere else", () => {
    const setters = files.filter((f) => /\.(css|tsx?)$/.test(f) && !/\.test\.tsx?$/.test(f))
      .filter((f) => /["']?--primary(-text|-hover)?["']?\]?\s*:/.test(read(f)));
    expect(setters).toEqual(["styles/tokens.css"]);
  });

  it("has no dark ink pair left", () => {
    expect(files.filter((f) => /\.(css|tsx?)$/.test(f) && f !== "test/direction.test.ts").filter((f) => read(f).includes("--ink-fill"))).toEqual([]);
  });

  it("paints Send like every other main button", () => {
    expect(all.filter((r) => r.selectors.some((s) => s.includes(".composer-send")) && (r.decls.background ?? r.decls["background-color"]))).toEqual([]);
  });
});

const FORCED = "(forced-colors: active)";
const NAV = ":is(.sidebar, .nav-sheet, .nav-list, .settings-nav ul, .project-tree) a";

describe("a gauge's track is seen on any ground (KIN-573)", () => {
  it.each([".meter-track", ".meter-track::-webkit-progress-bar"])("%s has a hairline edge in its own tone", (selector) => {
    expect(decl(selector, "box-shadow")).toBe("inset 0 0 0 1px var(--meter-edge)");
    expect(decl(".meter-track", "--meter-edge")).toContain("var(--fill)");
  });
});

describe("forced colours keep the edges (KIN-573)", () => {
  it.each([".meter-track", ".meter-track::-webkit-progress-bar"])("%s has an outline", (selector) => {
    expect(decl(selector, "outline", FORCED)).toContain("CanvasText");
  });

  it.each([".meter-track::-webkit-progress-value", ".meter-track::-moz-progress-bar"])("%s still shows how much", (selector) => {
    expect(decl(selector, "background", FORCED)).toBe("CanvasText");
  });

  it("the foot of a dialog with more below is a border, above the content", () => {
    expect(decl(".dialog[data-more] .dialog-actions", "border-top")).toBe("1px solid var(--border)");
    expect(decl(".dialog-actions", "position")).toBe("relative");
  });
});

describe("selected is not hovered (criterion 3)", () => {
  it.each([
    ["a row of a list and the menu", ":is(.sidebar, .nav-sheet, .nav-list, .settings-nav ul, .wb-rail, .project-tree) a:hover", `${NAV}[aria-current]`, `${NAV}[aria-current]::before`],
    ["a search result", ":is(.sidebar, .nav-sheet, .nav-list, .settings-nav ul, .wb-rail, .project-tree) a:hover", '.palette-row[aria-selected="true"]', '.palette-row[aria-selected="true"]::before'],
  ])("%s: another background and a mark", (_, hover, selected, mark) => {
    expect(decl(hover, "background")).toBe("var(--state-hover)");
    expect(decl(selected, "background")).toBe("var(--state-selected)");
    expect([decl(mark, "background"), decl(mark, "position"), decl(mark, "content")]).toEqual(["var(--accent)", "absolute", '""']);
  });

  // Round two: the row a person is on is the one strong place of a screen. What stands around it is neutral, and its second
  // sign is a heavier word or a raised shape.
  it.each([
    ["the rail", ".wb-rail a[aria-current]", ".wb-rail a[aria-current]"],
    ["an open task's tab", ".wb-tab[data-current]", ".wb-tab[data-current] a"],
  ])("%s: the ordinary fill and a heavier word, no Honey", (_, place, word) => {
    expect(decl(place, "background")).toBe("var(--action-fill)");
    expect(decl(word, "font-weight")).toBe("var(--weight-strong)");
    expect(decl(`${place}::before`, "background") ?? decl(`${place}::after`, "background")).toBeUndefined();
  });

  it("gives the selected tint to rows only", () => {
    const tinted = all.filter((r) => /--state-selected\b/.test(`${r.decls.background} ${r.decls["background-color"]} ${r.decls["background-image"]}`));
    expect(tinted.flatMap((r) => r.selectors).filter((s) => /segment|\.tab\b|wb-tab|wb-rail|\.button/.test(s))).toEqual([]);
  });

  it("a page's tab: the bar in the text colour", () => {
    expect(decl(".tab::after", "background")).toBe("var(--text)");
  });

  it("a segment: a raised neutral thumb and its word in strong", () => {
    const thumb = ".segments label:has(:checked)::before";
    expect([decl(thumb, "background"), decl(thumb, "box-shadow")]).toEqual(["var(--thumb)", "var(--shadow-thumb)"]);
    expect(decl(".segments label:has(:checked)", "font-weight")).toBe("var(--weight-strong)");
  });

  // The header's switches have no word: cascade.test.tsx.
  it("a tablet's open tabs are as tall as every control (44 px on touch)", () => {
    expect(decl(".wb-tab a", "min-height")).toBe("var(--control-h)");
  });

  it("a stale meter is hollow, unlike one within its limits", () => {
    expect(decl(".meter-muted .meter-track::-webkit-progress-value", "background")).toBe("var(--surface)");
  });

  it("a segment's radio covers it, so a click on the control reaches the control", () => {
    expect([decl(".segments input", "position"), decl(".segments input", "inset"), decl(".segments input", "opacity")]).toEqual(["absolute", "0", "0"]);
  });

  it("a toggle that is on: a fill the hover does not have, and a ring", () => {
    expect(decl('.button[aria-pressed="true"]', "background")).toBe("var(--action-fill)");
    expect(decl('.button[aria-pressed="true"]', "box-shadow")).toMatch(/^inset 0 0 0 .*var\(--muted\)$/);
  });

  it("no feature sheet draws a selected row of its own in these places", () => {
    const own = all.filter((r) => r.selectors.some((s) => /^\.wb-rows a(:hover|\[aria-current\])$/.test(s)));
    expect(own).toEqual([]);
    const bent = all.filter((r) => /^inset 3px 0 0 .*var\(--accent\)$/.test(r.decls["box-shadow"] ?? ""));
    expect(bent.flatMap((r) => r.selectors)).toEqual([]);
  });

  it("keeps the marks where forced colours remove backgrounds", () => {
    expect(decl(`${NAV}[aria-current]::before`, "background", FORCED)).toBe("Highlight");
    expect(decl(".segments label:has(:checked)::before", "outline", FORCED)).toMatch(/Highlight/);
    expect(decl(".wb-rail a[aria-current]:not(:focus-visible)", "outline", FORCED)).toMatch(/Highlight/);
    expect(decl(".wb-tab[data-current]", "outline", FORCED)).toMatch(/Highlight/);
    // Never in place of the focus ring, which is an outline too.
    expect(decl('.button[aria-pressed="true"]:not(:focus-visible)', "outline", FORCED)).toMatch(/Highlight/);
    expect(decl('.button[aria-pressed="true"]', "border-color", FORCED)).toBe("Highlight");
  });
});

describe("roles of actions and fields (criterion 5)", () => {
  it("draws a text ghost without a frame, in the link colour and the label weight", () => {
    expect(decl(".button", "border")).toBe("var(--control-border) solid transparent"); // forced colours draw it
    expect(decl(".button.ghost", "border-color")).toBeUndefined();
    expect(decl(".button.ghost", "background")).toBe("transparent");
    expect(decl(".button.ghost", "color")).toBe("var(--link)");
    expect(decl(".button", "font-weight")).toBe("var(--weight-label)");
  });

  it("keeps the focus ring on every button and lets it follow the element's own corner", () => {
    expect([decl(":root", "--focus-ring"), decl(":focus-visible", "outline")]).toEqual(["3px", "var(--focus-ring) solid var(--focus)"]);
    expect(decl(":focus-visible", "border-radius")).toBeUndefined();
    expect(all.filter((r) => r.selectors.some((s) => s.startsWith(".button")) && /none|^0/.test(r.decls.outline ?? ""))).toEqual([]);
  });

  it("gives an action, a field and a surface radius roles of their own, in both densities", () => {
    expect(["--radius-action", "--radius-field", "--radius-surface"].map((t) => decl(":root", t))).toEqual(["var(--radius-full)", "var(--radius)", "var(--radius-lg)"]);
    // A var() resolves where it is declared, so the compact block repeats the two whose tier changes there.
    expect([compact["--radius-field"], compact["--radius-surface"]]).toEqual(["var(--radius)", "var(--radius-lg)"]);
    expect(decl(".button", "border-radius")).toBe("var(--radius-action)");
    for (const field of ["input", "select", "textarea", ".combobox-trigger"]) expect([field, decl(field, "border-radius")]).toEqual([field, "var(--radius-field)"]);
    expect(decl(".card", "border-radius")).toBe("var(--radius-surface)");
  });
});

describe("fields, links, amounts and rhythm (round two)", () => {
  it("draws a field on the surface's own ground with the light edge, stronger under the pointer", () => {
    for (const f of ["input", "select", "textarea", ".combobox-trigger"])
      expect([f, decl(f, "background") ?? decl(f, "background-color"), decl(f, "border")]).toEqual([f, "var(--surface)", "var(--control-border) solid var(--field-edge)"]);
    expect(decl('.combobox-trigger:hover:not(:disabled, [aria-invalid="true"])', "border-color")).toBe("var(--muted)");
  });

  it("gives a one-line select the browser's arrow back in forced colours", () => {
    const select = "select:where(:not([multiple])):where(:not([size]))";
    expect(decl(select, "appearance")).toBe("none");
    expect([decl(select, "appearance", FORCED), decl(select, "background-image", FORCED)]).toEqual(["auto", "none"]);
  });

  it("sets the title of a thing in a list in the text colour, its line only under the pointer and in the focus", () => {
    for (const s of [".row-link", ".queue-item-title", ".project-link"]) expect([s, decl(s, "color"), decl(s, "font-weight")]).toEqual([s, "var(--text)", "var(--weight-label)"]);
    const quiet = all.filter((r) => r.decls["text-decoration"] === "none" && r.selectors.some((s) => s.includes(".overview-list-title")));
    expect(quiet).toHaveLength(1);
    expect(quiet[0]!.selectors.every((s) => s.endsWith(":not(:hover, :focus-visible)"))).toBe(true);
  });

  it("draws an amount that is neither good nor bad in --chart, never in the accent", () => {
    expect(decl(":root", "--chart")).toBe("var(--field-edge)");
    expect([decl(".chart-column", "fill"), decl(".chart-line", "stroke"), decl(".meter", "--meter-fill")]).toEqual(["var(--chart)", "var(--chart)", "var(--chart)"]);
  });

  it("spaces headings and sentences by role, and a stack by its gap alone", () => {
    for (const h of ["h2", "h3", "h4"]) expect([h, decl(h, "margin-block"), decl(`${h}:where(:first-child)`, "margin-block-start")]).toEqual([h, "var(--gap-section) var(--gap-head)", "0"]);
    expect(decl("p", "margin-block")).toBe("var(--gap-text)");
    expect(decl(".stack > :where(*)", "margin-block")).toBe("0");
  });
});

describe("roles of text (criterion 6)", () => {
  it("sets the interface at 14 px in compact density and 16 px elsewhere, reading at 16 px always", () => {
    expect([decl(":root", "--size-ui"), decl(":root", "--leading-ui")]).toEqual(["16px", "24px"]);
    expect([compact["--size-ui"], compact["--leading-ui"]]).toEqual(["var(--size-compact)", "var(--leading-compact)"]);
    expect([decl(":root", "--size-read"), decl(":root", "--leading-read")]).toEqual(["16px", "24px"]);
    expect([compact["--size-read"], compact["--leading-read"]]).toEqual([undefined, undefined]);
  });

  it("takes them in the frames, the chat and the Markdown", () => {
    for (const s of [".shell", ".workbench", ".dialog"]) expect([s, decl(s, "font-size")]).toEqual([s, "var(--size-ui)"]);
    for (const s of [".md", ".message-list-content", ".composer-text"]) expect([s, decl(s, "font-size")]).toEqual([s, "var(--size-read)"]);
  });

  it("keeps sentences of the interface at a line height of 1.5 (WCAG 1.4.8)", () => {
    expect(decl(":where(.shell, .workbench, .dialog) p", "line-height")).toBe("1.5");
  });
});

// KIN-635: one language of states on every atom, and nothing of a template's look. Every stylesheet, features' too.
describe("one language of states (KIN-635)", () => {
  const sheets = files.filter((f) => f.endsWith(".css") && !f.startsWith("gallery/") && f !== "styles.css");
  const every: { where: string; prop: string; value: string }[] = [];
  for (const f of sheets)
    parse(read(f)).walkDecls((d) => void every.push({ where: `${f} ${(d.parent as Rule).selector?.replace(/\s+/g, " ")}`, prop: d.prop, value: d.value }));
  const offending = (test: (d: (typeof every)[number]) => boolean) => every.filter(test).map((d) => `${d.where} { ${d.prop}: ${d.value} }`);

  it("draws every focus ring --focus-ring wide", () => {
    expect(offending((d) => d.prop === "outline" && d.value.includes("var(--focus)") && !d.value.startsWith("var(--focus-ring) "))).toEqual([]);
  });

  it("fades a disabled control by --disabled-opacity alone", () => {
    expect(offending((d) => d.prop === "opacity" && /disabled/.test(d.where) && !["var(--disabled-opacity)", "1"].includes(d.value))).toEqual([]);
  });

  it("answers the pointer with the veil", () => {
    for (const s of [".activity-fold-head:hover", ".disclosure > summary:hover", ".user-menu-item:hover", '.decision-option-live:not(:has([aria-disabled])):hover']) {
      const rules: string[] = [];
      for (const f of sheets)
        parse(read(f)).walkRules((r) => {
          if (r.selectors.includes(s)) r.walkDecls(/^background(-color)?$/, (d) => void rules.push(d.value));
        });
      expect([s, rules]).toEqual([s, ["var(--state-hover)"]]);
    }
  });

  it.each([".activity-fold-head", ".wb-tab", ".wb-tab-close", ".message-actions"])("%s changes over time, not at once", (selector) => {
    const moves = every.filter((d) => d.prop === "transition" && d.where.endsWith(` ${selector}`));
    expect(moves.map((d) => d.value).join()).toContain("var(--motion-fast)");
  });

  it("writes no label in capitals", () => {
    expect(offending((d) => d.prop === "text-transform" && d.value === "uppercase")).toEqual([]);
  });

  it("takes the measure of running text from --width-text", () => {
    expect(offending((d) => /^max-(width|inline-size)$/.test(d.prop) && /\dch\b/.test(d.value))).toEqual([]);
    expect(decl(".md :is(p, ul, ol, blockquote)", "max-width")).toBe("var(--width-text)");
  });

  it("gives what floats the floating shadow and an edge forced colours draw", () => {
    expect([decl(".notice", "border"), decl(".notice", "box-shadow")]).toEqual(["1px solid transparent", "var(--shadow-float)"]);
  });

  it("keeps the lift of the chat's cards and the dialog's scrim among the tokens", () => {
    expect(every.filter((d) => d.prop === "--shadow-lift" || d.prop === "--scrim").map((d) => d.where.split(" ")[0])).toEqual(["styles/tokens.css", "styles/tokens.css"]);
    expect(decl(".dialog::backdrop", "background")).toBe("var(--scrim)");
    expect(decl(".composer", "box-shadow")).toBe("var(--shadow-lift)");
  });

  it("keeps the headings below h3 on the scale, never the browser's 11 px", () => {
    for (const h of ["h4", "h5", "h6"]) expect([h, decl(h, "font-size"), decl(h, "line-height")]).toEqual([h, "var(--size-ui)", "var(--leading-ui)"]);
  });

  it("rings a tag's dot, so any stored colour is seen on either theme", () => {
    expect(decl(".tag-dot", "box-shadow")).toBe("0 0 0 1px var(--field-edge)");
  });
});
