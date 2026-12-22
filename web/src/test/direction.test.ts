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

describe("selected is not hovered (criterion 3)", () => {
  const NAV = ":is(.sidebar, .nav-sheet, .nav-list, .settings-nav ul, .wb-rail, .project-tree) a";
  it.each([
    ["a row of a list, the menu and the rail", `${NAV}:hover`, `${NAV}[aria-current]`, `${NAV}[aria-current]::before`],
    ["a search result", `${NAV}:hover`, '.palette-row[aria-selected="true"]', '.palette-row[aria-selected="true"]::before'],
    ["a task's tab", ".wb-tab:hover", ".wb-tab[data-current]", ".wb-tab[data-current]::after"],
  ])("%s: another background and a mark", (_, hover, selected, mark) => {
    expect(decl(hover, "background")).toBe("var(--state-hover)");
    expect(decl(selected, "background")).toBe("var(--state-selected)");
    expect([decl(mark, "background"), decl(mark, "position"), decl(mark, "content")]).toEqual(["var(--accent)", "absolute", '""']);
  });

  it("a segment: the selected tint and a ring", () => {
    expect(decl(".segments label:has(:checked)::before", "background-image")).toBe("var(--state-selected-layer)");
    expect(decl(":root", "--state-selected-layer")).toBe("linear-gradient(var(--state-selected), var(--state-selected))");
    expect(decl(".segments label:has(:checked)::before", "box-shadow")).toMatch(/^inset 0 0 0 .*var\(--accent\)$/);
  });

  it("a segment's radio covers it, so a click on the control reaches the control", () => {
    expect([decl(".segments input", "position"), decl(".segments input", "inset"), decl(".segments input", "opacity")]).toEqual(["absolute", "0", "0"]);
  });

  it("a toggle that is on: a fill the hover does not have, and a ring", () => {
    expect(decl('.button[aria-pressed="true"]', "background")).toBe("var(--action-fill)");
    expect(decl('.button[aria-pressed="true"]', "box-shadow")).toMatch(/^inset 0 0 0 .*var\(--border-strong\)$/);
  });

  it("no feature sheet draws a selected row of its own in these places", () => {
    const own = all.filter((r) => r.selectors.some((s) => /^\.wb-(rows|rail) a(:hover|\[aria-current\])$/.test(s)));
    expect(own).toEqual([]);
    const bent = all.filter((r) => /^inset 3px 0 0 .*var\(--accent\)$/.test(r.decls["box-shadow"] ?? ""));
    expect(bent.flatMap((r) => r.selectors)).toEqual([]);
  });

  it("keeps the marks where forced colours remove backgrounds", () => {
    expect(decl(`${NAV}[aria-current]::before`, "background", "(forced-colors: active)")).toBe("Highlight");
    expect(decl(".segments label:has(:checked)::before", "outline", "(forced-colors: active)")).toMatch(/Highlight/);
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
    expect(decl(":focus-visible", "outline")).toBe("3px solid var(--focus)");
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
