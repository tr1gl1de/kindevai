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

  it("gives an action and a field the corner of a control, a surface the next one (KIN-672: no pills)", () => {
    expect(["--radius-action", "--radius-field", "--radius-surface"].map((t) => decl(":root", t))).toEqual(["var(--radius)", "var(--radius)", "var(--radius-lg)"]);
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
    expect([decl(":root", "--size-read"), decl(":root", "--leading-read")]).toEqual(["16px", "26px"]);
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

// KIN-672: docs/design/calm-ui.md as a contract: type, space, tone instead of lines.
describe("calm foundation (KIN-672)", () => {
  it("sets the compact scale: h1 24/32, h2 16/24, h3 14/20, caption 12/18", () => {
    expect(["h1", "h2", "h3"].map((h) => [compact[`--size-${h}`], compact[`--leading-${h}`]])).toEqual([["24px", "32px"], ["16px", "24px"], ["14px", "20px"]]);
    expect([decl(":root", "--size-caption"), decl(":root", "--leading-caption")]).toEqual(["12px", "18px"]);
  });

  it("keeps touch and the Mini App at 16/24 and a phone's h1 at 28 px", () => {
    expect([decl(":root", "--size-ui"), decl(":root", "--leading-ui")]).toEqual(["16px", "24px"]);
    expect(decl(":root", "--size-h1", "(max-width: 767.98px)")).toBe("28px");
  });

  it("knows three weights under the old role names", () => {
    expect(["text", "quiet", "label", "strong", "heading"].map((w) => decl(":root", `--weight-${w}`))).toEqual(["400", "400", "500", "600", "600"]);
  });

  it("sets h1 and the agent's prose in the display face, and nothing else", () => {
    const display = files.filter((f) => f.endsWith(".css") && !f.startsWith("gallery/") && f !== "styles/tokens.css")
      .flatMap((f) => {
        const out: string[] = [];
        parse(read(f)).walkDecls("font-family", (d) => void (d.value === "var(--font-display)" && out.push(...(d.parent as Rule).selectors)));
        return out;
      });
    expect(display.sort()).toEqual([
      ".message-agent > .message-answer .md :is(p, ul, ol, blockquote)", ".message-agent > .message-answer > :is(.chat-plain-text, .discussion-text)", "h1"]);
  });

  it("lets reading text have its 26 px, and never sets a heading in it smaller than the text", () => {
    expect(decl(".md p", "line-height")).toBe("var(--leading-read)");
    for (const h of ["h3", "h4", "h5", "h6"]) expect([h, decl(`.md ${h}`, "font-size")]).toEqual([h, "var(--size-read)"]);
  });

  it("spaces by 4/8/12/16/24/32/48, sections by 32, and a list row by its own token", () => {
    expect([4, 8, 12, 16, 24, 32, 48].map((n) => decl(":root", `--space-${n}`))).toEqual(["4px", "8px", "12px", "16px", "24px", "32px", "48px"]);
    expect(["--gap-section", "--gap-head", "--gap-text", "--row-pad"].map((t) => decl(":root", t))).toEqual(["var(--space-32)", "var(--space-8)", "var(--space-12)", "var(--space-12)"]);
    expect(decl(".data-list-row", "padding")).toBe("var(--row-pad) 0");
  });

  it("parts panels and cards by tone: no panel shadow or edge, a card takes the ground its place gives it", () => {
    expect(files.filter((f) => f.endsWith(".css")).filter((f) => /--shadow-panel|--panel-edge/.test(read(f)))).toEqual([]);
    expect([decl(".wb-float", "border"), decl(".wb-float", "box-shadow")]).toEqual(["1px solid transparent", undefined]);
    expect([decl(":root", "--card-ground"), decl(".wb-float", "--card-ground"), decl(".card", "background")]).toEqual(["var(--surface)", "var(--bg)", "var(--card-ground)"]);
  });

  it("draws a well by a veil, so it is seen on a card of any ground, and a block of code with a surface's corner", () => {
    const wells = [".chip", ".md pre", ".md :not(pre, .chip) > code", ".code-block", ".folded-output pre", ".command", ".secret-value"];
    for (const s of wells) expect([s, decl(s, "background")]).toEqual([s, "var(--well)"]);
    expect(decl(":root", "--well")).toBe("color-mix(in srgb, var(--text) 5%, transparent)");
    for (const s of [".md pre", ".code-block"]) expect([s, decl(s, "border-radius")]).toEqual([s, "var(--radius-lg)"]);
  });

  it("gives every surface that holds cards the card's other tone, and a block of a page the card's ground", () => {
    for (const s of [".wb-float", ".context-panel", ".popover"]) expect([s, decl(s, "background"), decl(s, "--card-ground")]).toEqual([s, "var(--surface)", "var(--bg)"]);
    for (const s of [".section-block", ".section-stack", ".card .form-footer.sticky"]) expect([s, decl(s, "background")]).toEqual([s, "var(--card-ground)"]);
  });

  // The quiet --border is a line between things; what has a meaning of its own (how far, what follows what) keeps 3:1.
  it("draws a slider's track and the line between the steps of a task in --field-edge", () => {
    expect(decl(".slider-track > input::-moz-range-track", "background")).toBe("var(--field-edge)");
    expect(decl(".slider-track > input::-webkit-slider-runnable-track", "background")).toContain("var(--field-edge)");
    expect(read("features/tasks/stepFeed.css")).toContain("linear-gradient(var(--field-edge), var(--field-edge))");
  });

  // Criterion 5: the how-to the next tasks follow stays short, in both languages, and names the real radii.
  it.each(["calm-ui.md", "calm-ui.ru.md"])("docs/design/%s is at most 100 lines and its table of corners is the tokens'", (name) => {
    const doc = read(`../../docs/design/${name}`);
    expect(doc.split("\n").length).toBeLessThanOrEqual(100);
    for (const t of ["--radius-sm", "--radius", "--radius-lg", "--radius-xl"]) {
      const row = doc.split("\n").find((l) => l.startsWith(`| \`${t}\``))!;
      expect([t, `${row.split("|")[2]!.trim()}px`]).toEqual([t, decl(":root", t)]);
    }
    expect(doc).toContain("`--radius-full`");
  });
});
