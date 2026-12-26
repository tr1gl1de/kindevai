// @vitest-environment node
// KIN-120: Brand System v1.0 layout, type scale and motion (components.md, brandbook §04). jsdom has no layout, so
// the stylesheets are the contract here; Playwright checks the rendered result at 360/768/1440 px.
import { readFileSync, readdirSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { baseCss } from "./baseCss";

const src = fileURLToPath(new URL("..", import.meta.url));
const strip = (s: string) => s.replace(/\/\*[\s\S]*?\*\//g, "");
const base = strip(baseCss());
const sheets: Record<string, string> = {
  "styles.css": base,
  ...Object.fromEntries(
    readdirSync(`${src}/features`, { withFileTypes: true })
      .filter((d) => d.isDirectory())
      .flatMap((d) =>
        readdirSync(`${src}/features/${d.name}`)
          .filter((f) => f.endsWith(".css"))
          .map((f) => [`features/${d.name}/${f}`, strip(readFileSync(`${src}/features/${d.name}/${f}`, "utf8"))]),
      ),
  ),
};

// Every `selector { declarations }` rule with the @media condition it sits in ("" at top level). Nested rules are
// rules of their own; their parent keeps only its own declarations.
type Rule = { media: string; selector: string; decls: Record<string, string> };
function rules(css: string): Rule[] {
  const out: Rule[] = [];
  const stack: { at: boolean; head: string; body: string }[] = [];
  let head = "";
  for (const ch of css) {
    if (ch === "{") {
      stack.push({ at: head.trim().startsWith("@"), head: head.trim().replace(/\s+/g, " "), body: "" });
      head = "";
    } else if (ch === ";") {
      if (stack.length) stack[stack.length - 1]!.body += `${head};`;
      head = "";
    } else if (ch === "}") {
      const top = stack.pop();
      if (top && !top.at) {
        const decls = Object.fromEntries(
          `${top.body}${head}`
            .split(";")
            .filter((d) => d.includes(":"))
            .map((d) => [d.slice(0, d.indexOf(":")).trim(), d.slice(d.indexOf(":") + 1).trim()]),
        );
        out.push({ media: stack.filter((s) => s.at).map((s) => s.head).join(" "), selector: top.head, decls });
      }
      head = "";
    } else {
      head += ch;
    }
  }
  return out;
}

const all = Object.entries(sheets).flatMap(([file, css]) => rules(css).map((r) => ({ file, ...r })));
const find = (selector: string, media = "") =>
  all.filter((r) => r.selector.split(",").map((s) => s.trim()).includes(selector) && r.media === media);
const decl = (selector: string, prop: string, media = "") =>
  find(selector, media).map((r) => r.decls[prop]).filter((v) => v !== undefined).at(-1);

const DESKTOP = "@media (min-width: 1024px)";

describe("layout", () => {
  it("puts the navigation in a 240–264 px sidebar from 1024 px, under a 64 px header", () => {
    expect(decl(".shell", "grid-template-columns", DESKTOP)).toMatch(/^var\(--sidebar\) minmax\(0, 1fr\)$/);
    const sidebar = parseInt(decl(":root", "--sidebar") ?? "", 10);
    expect(sidebar).toBeGreaterThanOrEqual(240);
    expect(sidebar).toBeLessThanOrEqual(264);
    expect(decl(":root", "--header")).toBe("64px");
    expect(decl(".topbar", "min-height")).toBe("var(--header)");
    expect(decl(".sidebar", "display", DESKTOP)).toBe("flex");
    expect(decl(".sidebar", "overflow-y", DESKTOP)).toBe("auto");
  });

  // KIN-505: the window never scrolls on a desktop: the frame is one screen tall and only its panes scroll, so the page
  // cannot scroll past its content into an empty area (e2e/page-scroll.e2e.ts measures it in a browser).
  it("keeps the frame one screen tall from 1024 px and scrolls the page, the sidebar and the panel inside it", () => {
    expect(decl(".shell", "height", DESKTOP)).toBe("calc(100dvh - var(--safe-top) - var(--safe-bottom))");
    expect(decl(".shell", "min-height", DESKTOP)).toBe("0");
    expect(decl(".shell", "overflow", DESKTOP)).toBe("hidden");
    expect(decl(".shell", "grid-template-rows", DESKTOP)).toBe("auto minmax(0, 1fr)");
    expect(decl(".content", "overflow-y", DESKTOP)).toBe("auto");
    // A visually hidden live region or any other absolutely placed part of the page scrolls with it, inside the pane,
    // instead of standing at its place in the page and stretching the window (it did: 1437 px on a 900 px screen).
    expect(decl(".content", "position", DESKTOP)).toBe("relative");
    expect(decl(".shell", "position", DESKTOP)).toBe("relative");
    expect(decl(".sidebar", "align-self", DESKTOP)).toBe("stretch");
    expect(decl(".sidebar", "max-height", DESKTOP)).toBeUndefined();
    // Nothing is measured against the old page height any more.
    expect(decl("html", "scroll-padding-top", DESKTOP)).toBeUndefined();
  });

  // KIN-505 review: a bar that sticks to the bottom of the page sticks to the bottom of the pane from 1024 px. The pane
  // already ends above the safe area (the frame is shortened by it) and there is no tab bar: the inset is not added twice.
  it("sticks bottom bars to the pane's own bottom from 1024 px", () => {
    expect([".form-footer.sticky", ".gh-bulkbar"].map((bar) => decl(bar, "bottom", DESKTOP))).toEqual(["0", "0"]);
    expect(decl(".form-footer.sticky", "padding-bottom", DESKTOP)).toBe("var(--space-12)");
  });

  // KIN-505 review: on a very short window (a phone on its side with a desktop width) or on paper the page flows and the
  // window scrolls as before, instead of a pane a few lines tall or a page cut at the frame's bottom.
  it("lets the page flow again on very short windows and in print", () => {
    const SHORT = "@media print, (min-width: 1024px) and (max-height: 479.98px)";
    expect(decl(".shell", "height", SHORT)).toBe("auto");
    expect(decl(".shell", "overflow", SHORT)).toBe("visible");
    expect(decl(".content", "overflow-y", SHORT)).toBe("visible");
  });

  // KIN-157: language, theme and sign-out live in the user menu, so the header is one 64 px row on phones too.
  it("keeps the header in one row at every width", () => {
    expect(decl(".topbar", "flex-wrap")).toBe("nowrap");
    expect(decl(".topbar", "flex-wrap", "@media (max-width: 600px)")).toBeUndefined();
    expect(decl(".user-menu-login", "position", "@media (max-width: 600px)")).toBe("absolute");
  });

  it("keeps the content within 1600 px and long text within 75 letters a line", () => {
    expect(decl(".content", "max-width")).toBe("var(--width-list)");
    // From 1024 px the page scrolls across the whole centre (the wheel works over its margins, the scrollbar is at the
    // edge), and the padding keeps the same 1600 px column.
    expect(decl(".content", "max-width", DESKTOP)).toBe("none");
    expect(decl(".content", "padding-inline", DESKTOP)).toBe("max(var(--space-32), calc((100% - var(--width-list)) / 2 + var(--space-32)))");
    expect(decl(".content p", "max-width")).toBe("var(--width-text)");
    expect(decl(":root", "--width-list")).toBe("1600px");
    expect(decl(":root", "--width-text")).toBe("55ch");
  });
});

// KIN-163: phones and the Telegram Mini App.
const TOUCH = "@media (pointer: coarse), (max-width: 767.98px)";

describe("phones and the Telegram Mini App", () => {
  // KIN-635: the body already holds the insets as padding: a screen of 100vh under them is always taller than the view.
  it("fills the view, not more, on the screens that stand a whole view tall", () => {
    for (const screen of [".center", ".auth-layout", ".shell"]) {
      expect([screen, decl(screen, "min-height")]).toEqual([screen, "calc(100dvh - var(--safe-top) - var(--safe-bottom))"]);
    }
  });

  // A WebView without dvh (Chrome < 108, iOS < 15.4) drops the whole declaration: vh stands before it.
  it("keeps those screens a view tall where dvh is not known", () => {
    for (const [file, screen] of [["styles/page.css", ".center"], ["features/identity/identity.css", ".auth-layout"], ["styles/shell.css", ".shell"]] as const) {
      const rule = strip(readFileSync(`${src}/${file}`, "utf8")).split(`${screen} {`)[1]!.split("}")[0]!;
      const heights = rule.split(";").map((d) => d.trim()).filter((d) => d.startsWith("min-height:"));
      expect([screen, heights]).toEqual([screen, ["100vh", "100dvh"].map((unit) => `min-height: calc(${unit} - var(--safe-top) - var(--safe-bottom))`)]);
    }
  });

  it("lets the page reach under the notch and keeps it clear with the safe-area insets", () => {
    const html = readFileSync(`${src}/../index.html`, "utf8");
    expect(html).toMatch(/<meta name="viewport" content="[^"]*viewport-fit=cover/);
    for (const side of ["top", "right", "bottom", "left"]) {
      // The device inset (browser or Telegram full screen) plus the area under Telegram's own controls.
      expect(decl(":root", `--safe-${side}`)).toBe(
        `calc(max(env(safe-area-inset-${side}, 0px), var(--tg-safe-area-inset-${side}, 0px)) + var(--tg-content-safe-area-inset-${side}, 0px))`,
      );
    }
    expect(decl("body", "padding")).toBe("var(--safe-top) var(--safe-right) var(--safe-bottom) var(--safe-left)");
    expect(decl(".notices", "bottom")).toBe("calc(var(--space-16) + var(--safe-bottom) + var(--bottom-bar))");
  });

  it("makes standalone links and disclosures at least 44 px tall on touch screens and phones", () => {
    const targets = [".skip-link", ".breadcrumbs a", ".card-footer a", ".card-actions a", ".runner-list a", ".touch-link", ".touch-links a"];
    expect(targets.map((s) => [s, decl(s, "min-height", TOUCH), decl(s, "display", TOUCH)])).toEqual(
      targets.map((s) => [s, "var(--tap)", "inline-flex"]),
    );
    expect(decl("summary", "padding-block", TOUCH)).toBe("var(--space-12)");
    // Which links say so (KIN-339) is checked on the rendered screens: e2e/support/touch.ts.
    // Not every link in a list item: one inside running text must not turn into a 44 px block.
    expect(decl("li > a", "display", TOUCH)).toBeUndefined();
  });

  // KIN-435: a message's icons may wait for the pointer where there is one, if the keyboard's focus shows them too.
  it("has no hover-only affordances: nothing is shown only on hover", () => {
    const hoverOnly = all.filter(
      (r) => /:hover/.test(r.selector) && !(r.media === "@media (hover: hover) and (pointer: fine)" && r.selector.includes(":focus-within")) && /^(display|visibility|opacity)$/.test(Object.keys(r.decls).join("|")),
    );
    expect(hoverOnly.map((r) => `${r.file}: ${r.selector}`)).toEqual([]);
  });
});

// KIN-501, KIN-582: the "Jump to latest" button stands in a row under the list: nothing is ever under it.
describe("message list", () => {
  it("gives the jump button its own room (WCAG 2.4.11)", () => {
    expect(decl(".message-list-frame[data-away]", "padding-block-end")).toBe("calc(var(--control-h) + var(--space-8))");
    expect(decl(".message-list-jump", "bottom")).toBe("var(--space-4)");
  });
});

// KIN-271: the tab bar below 1024 px and in the Telegram Mini App.
describe("tab bar", () => {
  it("sits on the safe area, with tabs of at least 44 px, and the page, the toast and the focus keep clear of it", () => {
    expect(decl(".tab-bar", "position")).toBe("fixed");
    expect(decl(".tab-bar", "padding")).toBe("0 var(--safe-right) var(--safe-bottom) var(--safe-left)");
    expect(decl(".tab-link", "min-height")).toBe("var(--control-h)");
    expect(decl(":root:has(.tab-bar)", "--bottom-bar")).toBe("calc(60px - var(--typing-room))"); // over 44 px
    expect(decl(":root", "--bottom-bar")).toBe("0px");
    expect(decl(".shell", "padding-bottom")).toBe("var(--bottom-bar)");
    expect(decl(":root:has(.tab-bar)", "scroll-padding-bottom")).toBe("calc(var(--bottom-bar) + var(--safe-bottom))");
  });

  it("gives way to Telegram's Main button and to the on-screen keyboard", () => {
    expect(decl(":root[data-tg-main-button] .tab-bar", "display")).toBe("none");
    expect(decl(":root[data-tg-main-button]:has(.tab-bar)", "--bottom-bar")).toBe("0px");
    const keyboard = all.filter((r) => r.media === "@media (pointer: coarse)" && /:focus\) \.tab-bar$/.test(r.selector));
    expect(keyboard.map((r) => r.decls.visibility)).toEqual(["hidden"]);
  });
});

// KIN-577: with the on-screen keyboard up nothing is left under the composer.
describe("phone composer", () => {
  const coarse = all.filter((r) => r.media === "@media (pointer: coarse)");

  const focused = "textarea, input:not([type=\"checkbox\"], [type=\"radio\"], [type=\"file\"], [type=\"range\"])";
  const rule = (selector: string) => coarse.find((r) => r.selector === selector)?.decls;

  it("gives the tab bar's room back while the bar is hidden by focus, by the same condition", () => {
    expect(rule(`.shell:has(main :is(${focused}):focus) .tab-bar`)?.visibility).toBe("hidden");
    expect(rule(`:root:has(.tab-bar):has(main :is(${focused}):focus)`)?.["--typing-room"]).toBe("60px");
    expect(decl(":root:has(.tab-bar)", "--bottom-bar")).toBe("calc(60px - var(--typing-room))");
  });

  // A tap elsewhere takes the focus at its mousedown: the page must not move before its click is delivered.
  it("brings the bar and its room back late, and hides them at once, reduced motion or not", () => {
    for (const [selector, property] of [[":root", "--typing-room"], [".tab-bar", "visibility"]] as const) {
      expect(rule(selector)?.["transition-property"]).toBe(`${property} !important`);
      expect(rule(selector)?.["transition-delay"]).toBe("var(--motion-slow) !important");
    }
    for (const hidden of coarse.filter((r) => r.selector.endsWith(":focus)") || r.selector.endsWith(":focus) .tab-bar"))) {
      expect(hidden.decls["transition-property"]).toBe("none !important");
    }
  });

  // KIN-636: a keyboard does move the focus before it scrolls to it, so nothing may be late: the bar and its room are back
  // at once, or the browser scrolls a control under the place the bar returns to.
  it("brings them back at once when the keyboard moves the focus on", () => {
    expect(rule(".shell:has(:focus-visible:not(select)) .tab-bar, :root:has(.tab-bar):has(:focus-visible:not(select))")?.["transition-property"]).toBe("none !important");
  });

  // A native select shows the focus ring after a tap too, so nothing may move for it: only the scroll on focus keeps clear.
  it("only keeps the scroll clear of the bar for a select", () => {
    expect(rule(":root:not([data-tg-main-button]):has(.tab-bar):has(select:focus-visible)")?.["scroll-padding-bottom"]).toBe("calc(60px + var(--safe-bottom))");
  });

  it("keeps a gap under the field when the page scrolls to it, so its focus ring is whole", () => {
    expect(rule(".composer")?.["scroll-margin-block-end"]).toBe("calc(var(--space-16) + var(--safe-bottom, 0px))");
    expect(rule(".composer-text")?.["scroll-margin-block-end"]).toBe("calc(var(--control-h) + var(--space-32) + var(--safe-bottom, 0px))");
  });

  it("lets an empty chat grow past its column, so nothing that follows lies on the field", () => {
    expect(decl(".chat-column:has(> .chat-welcome)", "min-block-size")).toBe("max-content");
  });

  it("does not count the safe area twice under the keyboard", () => {
    expect(decl(".composer", "margin-bottom")).toBe("max(0px, calc(var(--keyboard-inset) - var(--safe-bottom, 0px)))");
  });
});

// KIN-136, KIN-271: "business IDE" — a 360 px context panel as a third column (the shell asks for it from 1440 px) or a
// drawer over the page everywhere else, never a section under it.
describe("business IDE layout", () => {
  it("declares the context panel width as a token near 360 px", () => {
    expect(decl(":root", "--context-panel")).toBe("360px");
  });

  it("adds the context panel as a third column only while it is open there", () => {
    const column = '.shell[data-panel="column"]';
    expect(decl(column, "grid-template-columns")).toBe("var(--sidebar) minmax(0, 1fr) var(--context-panel)");
    expect(decl(column, "grid-template-areas")).toBe('"header header header" "sidebar main panel"');
    expect(decl(".shell", "grid-template-areas", DESKTOP)).toBe('"header header" "sidebar main"');
    // The panel is the column's full height and scrolls on its own (KIN-505: the frame is one screen tall).
    expect(decl(`${column} .context-panel`, "position")).toBeUndefined();
    expect(decl(`${column} .context-panel`, "align-self")).toBe("stretch");
    expect(decl(`${column} .context-panel`, "max-height")).toBeUndefined();
    expect(decl(".context-panel", "overflow-y")).toBe("auto");
  });

  it("opens the context panel as a drawer elsewhere, above the tab bar, animated with a motion token", () => {
    const drawer = '.shell[data-panel="drawer"] .context-panel';
    expect(decl(drawer, "position")).toBe("fixed");
    expect(decl(drawer, "width")).toBe("var(--context-panel)");
    expect(decl(drawer, "bottom")).toBe("calc(var(--bottom-bar) + var(--safe-bottom))");
    expect(decl(drawer, "animation")).toMatch(/var\(--motion-slow\)/);
    expect(decl(".shell", "grid-template-areas")).toBe('"header" "main"');
  });

  it("styles the tree and the panel with tokens only", () => {
    const own = all.filter((r) => /context-panel|project-tree|tree-|runner-status|runner-facts|panel-toggle/.test(r.selector));
    expect(own.length).toBeGreaterThan(0);
    const literal = own.flatMap((r) =>
      Object.entries(r.decls)
        .filter(([p, v]) => /colou?r|background|border|outline|shadow/.test(p) && /#[0-9a-f]{3,8}\b|rgba?\(|hsla?\(/i.test(v))
        .map(([p, v]) => `${r.selector} { ${p}: ${v} }`),
    );
    expect(literal).toEqual([]);
  });
});

// Comfortable (touch, Mini App): h1 32/40 (28/36 on a phone), h2 24/32, h3 20/28, interface 16/24. Compact: direction.test.ts.
const SCALE: Record<string, [string, string]> = {
  h1: ["32px", "40px"],
  h2: ["24px", "32px"],
  h3: ["20px", "28px"],
  body: ["16px", "24px"],
  compact: ["14px", "20px"],
  caption: ["12px", "18px"],
  code: ["13px", "21px"],
  // KIN-485: the text of a control (button, field, tab, menu item); compact density sets it to the compact step.
  control: ["16px", "24px"],
  // KIN-567: text by role; compact density sets the interface to the compact step (direction.test.ts).
  ui: ["16px", "24px"],
  read: ["16px", "26px"],
};

describe("type scale", () => {
  it.each(Object.entries(SCALE))("declares %s as %s", (step, [size, leading]) => {
    expect(decl(":root", `--size-${step}`)).toBe(size);
    expect(decl(":root", `--leading-${step}`)).toBe(leading);
  });

  // KIN-353: WCAG 1.4.8 (line height) and HIG (no text under 11 pt); headings are short and sit tighter.
  it("keeps running text at 1.5 and nothing under 12 px", () => {
    const px = (v: string) => Number.parseInt(v, 10);
    for (const step of ["body", "caption", "code", "read"]) expect(px(SCALE[step]![1]) / px(SCALE[step]![0])).toBeGreaterThanOrEqual(1.5);
    for (const sentence of ["p.small", "p.field-hint", "p.field-error"]) expect(decl(sentence, "line-height")).toBe("1.5"); // the compact step
    expect(Math.min(...Object.values(SCALE).map(([size]) => px(size)))).toBe(12);
  });

  it.each([
    ["h1", "h1"],
    [".page-heading", "h1"],
    ["h2", "h2"],
    ["h3", "h3"],
    ["body", "body"],
    ["code", "code"],
  ])("sets %s in the %s step", (selector, step) => {
    expect(decl(selector, "font-size")).toBe(`var(--size-${step})`);
    expect(decl(selector, "line-height")).toBe(`var(--leading-${step})`);
  });

  it("takes every font size and its line height from the scale", () => {
    const offenders = all
      .filter((r) => !r.selector.startsWith(":root") && r.decls["font-size"] !== undefined)
      .filter((r) => {
        const step = /^var\(--size-(\w+)\)$/.exec(r.decls["font-size"]!)?.[1];
        return !step || !(step in SCALE) || r.decls["line-height"] !== `var(--leading-${step})`;
      })
      .map((r) => `${r.file} ${r.selector} { font-size: ${r.decls["font-size"]}; line-height: ${r.decls["line-height"]} }`);
    expect(offenders).toEqual([]);
  });

  it("aligns digits in table cells", () => {
    expect(decl("td", "font-variant-numeric")).toBe("tabular-nums");
  });
});

describe("motion", () => {
  it("declares the 120/180/240 ms durations", () => {
    expect(decl(":root", "--motion-fast")).toBe("120ms");
    expect(decl(":root", "--motion-base")).toBe("180ms");
    expect(decl(":root", "--motion-slow")).toBe("240ms");
  });

  it("times every transition with a motion token", () => {
    const transitions = all.filter((r) => r.decls.transition !== undefined && !r.media.includes("prefers-reduced-motion"));
    expect(transitions.length).toBeGreaterThan(0);
    const offenders = transitions
      .filter((r) => /\d(m?s)\b/.test(r.decls.transition!) || !/var\(--motion-(fast|base|slow)\)/.test(r.decls.transition!))
      .map((r) => `${r.file} ${r.selector} { transition: ${r.decls.transition} }`);
    expect(offenders).toEqual([]);
  });

  it("times every animation with a motion token (KIN-161: spinner aside)", () => {
    const offenders = all
      .filter((r) => r.decls.animation !== undefined && !r.media.includes("prefers-reduced-motion") && r.selector !== ".spinner" && r.decls.animation !== "none")
      .filter((r) => !/var\(--motion-(fast|base|slow)\)/.test(r.decls.animation!))
      .map((r) => `${r.file} ${r.selector} { animation: ${r.decls.animation} }`);
    expect(offenders).toEqual([]);
  });

  it("flattens a nested card only on opt-in, behind the compact gate, and keeps a tone (KIN-433)", () => {
    const rulesOf = all.filter((r) => r.selector.includes("card-section"));
    expect(rulesOf.length).toBeGreaterThan(0);
    for (const r of rulesOf) {
      expect(r.media).toContain("(hover: hover) and (pointer: fine) and (not (any-pointer: coarse))");
      expect(r.selector).toContain(":root:not([data-tg]) [data-density=\"compact\"]");
      expect(r.selector).toContain(":not(.warn)");
      expect(r.decls.transform).toBe("none");
    }
    // KIN-470: a plain nested card only gets the concentric radius, nothing else changes.
    for (const r of all.filter((x) => /\.card \.card(,|$)/.test(x.selector))) expect(Object.keys(r.decls)).toEqual(["border-radius"]);
  });

  it("turns a list of cards into rows only on opt-in, behind the compact gate (KIN-466)", () => {
    const rowRules = all.filter((r) => r.selector.includes("card-rows"));
    expect(rowRules.length).toBeGreaterThan(0);
    for (const r of rowRules) {
      expect(r.media).toContain("(hover: hover) and (pointer: fine) and (not (any-pointer: coarse))");
      expect(r.selector).toContain(":root:not([data-tg]) [data-density=\"compact\"]");
    }
    // A tone keeps its surface: no rule that repaints or reframes a row may reach a .warn card.
    const repaint = rowRules.filter((r) => !r.selector.endsWith(":focus-visible") && ["background", "border-width", "border", "border-radius", "padding", "box-shadow"].some((k) => r.decls[k] !== undefined));
    expect(repaint.length).toBeGreaterThan(0);
    expect(repaint.every((r) => r.selector.includes(":not(.warn)"))).toBe(true);
    expect(rowRules.some((r) => r.selector.endsWith(".card.warn") && r.decls["margin-block"] === "var(--stack-gap)")).toBe(true);
    expect(rowRules.some((r) => r.selector.endsWith(".card:focus-visible") && r.decls["outline-offset"] === "-3px")).toBe(true);
    expect(rowRules.some((r) => r.decls.transform === "none" && r.decls["border-radius"] === "0")).toBe(true);
  });

  it("stacks the settings hub as rows only in compact density, behind the gate (KIN-469)", () => {
    const r = all.find((x) => x.selector.includes(".settings-list.card-rows"));
    expect(r?.media).toContain("(hover: hover) and (pointer: fine) and (not (any-pointer: coarse))");
    expect(r?.selector).toContain(":root:not([data-tg]) [data-density=\"compact\"]");
    expect(r?.decls["grid-template-columns"]).toBe("1fr");
  });

  it("keeps the compact settings row divider on hover (KIN-469)", () => {
    const r = all.find((x) => x.selector.includes(".settings-list.card-rows > li:hover"));
    expect(r?.media).toContain("(hover: hover) and (pointer: fine) and (not (any-pointer: coarse))");
    expect(r?.decls["border-color"]).toBe("var(--border)");
  });

  it("draws the machine load meters without boxes (KIN-486)", () => {
    expect(all.filter((x) => x.selector.includes(".machine-tiles.card-rows"))).toEqual([]);
  });

  it("gives feedback to press, hover, state change, toasts, the drawer, skeletons and new timeline items (KIN-161)", () => {
    // KIN-485: a key goes down by its lip; cards stay where they are (a hover lift on every card is a template, not feedback).
    expect(decl(".button:active:not(:disabled)", "transform")).toBe("translateY(var(--lip))");
    expect(decl(".button", "transition")).toMatch(/transform var\(--motion-fast\)/);
    expect(find(".cards > .card:hover", "@media (hover: hover)")).toEqual([]);
    expect(decl(".badge", "transition")).toMatch(/background-color var\(--motion-base\)/);
    expect(decl(".notice", "animation")).toMatch(/notice-in var\(--motion-base\)/);
    expect(decl('.notice[data-state="closed"]', "animation")).toMatch(/notice-out var\(--motion-base\)/);
    // KIN-447: a notice is click-through on a mouse (KIN-268) and takes the pointer on touch, to be swiped away.
    expect(decl(".notices", "pointer-events")).toBe("none");
    expect(decl(".notice", "pointer-events")).toBeUndefined();
    expect(decl(".notice", "pointer-events", "@media (pointer: coarse)")).toBe("auto");
    expect(decl(".skeleton-block", "animation")).toMatch(/skeleton-pulse/);
    expect(decl('[data-fresh="true"]', "animation")).not.toMatch(/arrive/); // a chat scrolls to it
    expect(decl('.arrivals > [data-fresh="true"]', "animation")).toMatch(/fresh-item.*\barrive var\(--motion-slow\)/s);
    expect(decl(".comb path", "animation")).toMatch(/comb-cell .* backwards$/); // once, then it stands still (KIN-341)
  });

  it("turns motion off when the user prefers reduced motion", () => {
    const reduced = all.filter((r) => r.media === "@media (prefers-reduced-motion: reduce)" && r.selector === "*");
    expect(reduced.map((r) => r.decls.transition)).toContain("none !important");
    expect(reduced.map((r) => r.decls.animation)).toContain("none !important");
    // KIN-272: '*' matches no pseudo-element. One rule each: an unknown one voids the whole selector list.
    for (const pseudo of ["*::before", "*::after", "*::backdrop", "*::-webkit-progress-value", "::view-transition-group(*)", "::view-transition-old(*)", "::view-transition-new(*)"]) {
      const own = all.filter((r) => r.media === "@media (prefers-reduced-motion: reduce)" && r.selector === pseudo);
      expect([pseudo, ...own.map((r) => [r.decls.animation, r.decls.transition])]).toEqual([pseudo, ["none !important", "none !important"]]);
    }
  });

  it("opens a dialog in 180 ms, a sheet from the bottom edge, and closes both in 120 ms (KIN-272)", () => {
    const phone = "@media (max-width: 767.98px)";
    expect(decl(".dialog", "animation")).toBe("dialog-in var(--motion-base) var(--ease-enter)");
    expect(decl(".dialog[data-leaving]", "animation")).toBe("dialog-out var(--motion-fast) var(--ease-exit) forwards");
    expect(decl(".dialog", "animation-name", phone)).toBe("sheet-in");
    expect(decl(".dialog[data-leaving]", "animation-name", phone)).toBe("sheet-out");
    expect(decl(".dialog[data-still]", "animation")).toBe("none");
    expect(decl(".dialog[data-still]::backdrop", "animation")).toBe("none");
  });

  it("moves by transform and opacity only, so nothing is laid out again (KIN-272)", () => {
    // Colours of a control or a new row repaint in place; a meter's fill is drawn inside the native bar.
    const paint = /^(opacity|transform|color|background-color|border-color|box-shadow|filter)$/;
    const offenders = all
      .filter((r) => r.decls.transition !== undefined && r.selector !== ".meter-track::-webkit-progress-value" && !r.media.includes("prefers-reduced-motion"))
      .flatMap((r) => r.decls.transition!.split(/,(?![^(]*\))/).map((x) => [r, x.trim().split(/\s/)[0]!] as const))
      .filter(([, prop]) => prop !== "none" && !paint.test(prop))
      .map(([r, prop]) => `${r.file} ${r.selector}: ${prop}`);
    expect(offenders).toEqual([]);
    const frames = Object.entries(sheets).flatMap(([file, css]) =>
      [...css.matchAll(/@keyframes ([\w-]+) \{((?:[^{}]*\{[^{}]*\})*)/g)].flatMap((m) => [...m[2]!.matchAll(/([\w-]+)\s*:/g)].map((d) => [`${file} ${m[1]}`, d[1]!] as const)),
    );
    expect(frames.length).toBeGreaterThan(0);
    expect(frames.filter(([, prop]) => !paint.test(prop))).toEqual([]);
  });
});

// KIN-485: the atoms' restyle (skill frontend-design): non-colour tokens only, the brand colours untouched.
describe("atoms (KIN-485)", () => {
  const GATE = "@media (hover: hover) and (pointer: fine) and (not (any-pointer: coarse))";
  const compact = all.find((r) => r.media === GATE && r.selector.includes('[data-density="compact"]') && r.decls["--control-h"] !== undefined)!;
  const PAD_Y = "calc((var(--control-h) - var(--leading-control)) / 2 - var(--control-border))";
  const px = (v: string | undefined) => Number.parseFloat(v ?? "NaN");

  // KIN-489 note: a 24 px line and 8 px padding kept compact controls at 42 px; the padding now follows --control-h.
  it("derives a control's padding from its height, so compact controls really are 32 px and comfortable ones 44 px", () => {
    expect(decl(":root", "--control-pad-y")).toBe(PAD_Y);
    expect(compact.decls["--control-pad-y"]).toBe(PAD_Y); // resolved again where --control-h changes
    expect(decl(":root", "--control-border")).toBe("1px");
    const height = (h: number, leading: number) => 2 * ((h - leading) / 2 - 1) + leading + 2;
    expect(height(44, px(decl(":root", "--leading-control")))).toBe(44);
    expect(compact.decls["--control-h"]).toBe("32px");
    expect([compact.decls["--size-control"], compact.decls["--leading-control"]]).toEqual(["var(--size-compact)", "var(--leading-compact)"]);
    expect(height(32, 20)).toBe(32);
  });

  it.each([".button", "input", ".combobox-trigger", ".menu-item", ".combobox-option", ".tab"])(
    "sizes %s by the control tokens: its text step, the derived padding, a border no wider than --control-border",
    (selector) => {
      const r = find(selector).find((x) => x.decls.padding !== undefined || x.decls["padding-block"] !== undefined)!;
      expect(r.decls["padding-block"] ?? r.decls.padding!.split(" ")[0]).toBe("var(--control-pad-y)");
      expect(find(selector).some((x) => x.decls["font-size"] === "var(--size-control)" && x.decls["line-height"] === "var(--leading-control)")).toBe(true);
      expect(find(selector).map((x) => x.decls.border ?? x.decls["border-width"]).filter((b) => b !== undefined && b !== "0" && !b.startsWith("var(--control-border)"))).toEqual([]);
    },
  );

  it("marks an invalid field with an inner ring instead of a wider border, so its size does not jump", () => {
    for (const sel of ['select[aria-invalid="true"]', 'textarea[aria-invalid="true"]', '.combobox-trigger[aria-invalid="true"]']) {
      expect(decl(sel, "border")).toBeUndefined();
      expect(decl(sel, "box-shadow")).toMatch(/inset 0 0 0 1px var\(--danger\)/);
    }
  });

  it("gives the main key a lip; only floating layers cast a shadow, cards stay flat", () => {
    expect(decl(".button", "box-shadow")).toBeUndefined();
    expect(decl(".button.primary", "box-shadow")).toBe("var(--shadow-lip)");
    expect(decl(".button:active:not(:disabled)", "box-shadow")).toBe("none");
    expect(find(".card").some((r) => r.decls["box-shadow"] !== undefined)).toBe(false);
    for (const sel of [".menu", ".popover", ".tooltip", ".dialog"]) expect([sel, decl(sel, "box-shadow")]).toEqual([sel, "var(--shadow-float)"]);
    // Shadows are inked with the brand's darkest colour in both themes, never a new colour.
    expect(decl(":root", "--shadow-ink")).toBe("var(--terminal-bg)");
  });

  it("tints a state badge with its own tone and keeps the text in the text colour", () => {
    for (const tone of ["info", "success", "danger"]) {
      expect(decl(`.tone-${tone}`, "background-color")).toBe(`color-mix(in srgb, var(--${tone}) var(--tint), transparent)`);
      expect(decl(`.tone-${tone}`, "color")).toBeUndefined();
    }
    expect(decl(".tone-warning", "background-color")).toBe("var(--warn-tint)"); // KIN-567: with its own text roles
  });

  it("shows the tooltip in reverse: page colour on text colour (the --bg on --text pair)", () => {
    expect([decl(".tooltip", "background"), decl(".tooltip", "color")]).toEqual(["var(--text)", "var(--bg)"]);
  });

  it("draws the current tab's mark without a border, so a tab's height and width never change with its state", () => {
    expect(decl(".tab", "border")).toBe("0");
    expect(decl(".tab::after", "position")).toBe("absolute");
    expect(decl('.tab[aria-selected="true"]', "font-weight")).toBeUndefined();
  });

  // Review of PR #558: the separator is the fact's own edge, so a wrapped fact never leaves it behind at a line's end.
  it("separates the facts of a row with a hairline on the fact itself, not a middle dot", () => {
    expect(find(".data-list-fact + .data-list-fact::before")).toEqual([]);
    expect(decl(".data-list-fact + .data-list-fact", "border-inline-start")).toBe("1px solid var(--border)");
    expect(decl(".data-list-fact + .data-list-fact", "padding-inline-start")).toBe("var(--space-8)");
  });

  it("keeps an invalid field visible in forced colours, where its danger ring is drawn in the system colour", () => {
    const r = find('[aria-invalid="true"]:not(:focus-visible)', "@media (forced-colors: active)")[0]!;
    expect(r.decls).toMatchObject({ outline: "1px solid CanvasText", "outline-offset": "-3px" });
  });

  it("gives a text box room above its first line, also in compact density", () => {
    for (const sel of ["textarea", "select[multiple]", "select[size]"]) expect([sel, decl(sel, "padding-block")]).toEqual([sel, "var(--space-8)"]);
  });

  it("lets a one-line select size itself from its floor, never a fixed height that could clip its text", () => {
    const sel = "select:where(:not([multiple])):where(:not([size]))";
    expect(decl(sel, "height")).toBeUndefined();
    expect([decl(sel, "min-height"), decl(sel, "padding-block"), decl(sel, "line-height")]).toEqual(["var(--control-h)", "0", "normal"]);
  });

  it("keeps the buttons under a list of facts off its last row (KIN-567)", () => {
    expect(decl(".details + .form-actions", "margin-block-start")).toBe("var(--space-12)");
  });
  // KIN-567: an icon has a shape of its own: no frame and no fill at rest, the text colour; the veil answers the pointer.
  it("draws an icon ghost in the text colour, without a frame", () => {
    expect(decl(".button.ghost.icon-button", "color")).toBe("var(--text)");
    expect(all.filter((r) => r.selector.includes(".button.ghost.icon-button") && (r.decls["border-color"] ?? r.decls.background))).toEqual([]);
    expect(decl(".button.ghost:hover:not(:disabled)", "background-color")).toBe("var(--state-hover)");
  });

  it("edges floating layers only on dark, with --border-strong, where shadows do not show", () => {
    expect(decl(":root", "--float-edge")).toBe("var(--border)");
    for (const sel of [':root:not([data-theme="light"])', ':root[data-theme="dark"]']) {
      const media = sel.includes("not") ? "@media (prefers-color-scheme: dark)" : "";
      expect([sel, decl(sel, "--float-edge", media)]).toEqual([sel, "var(--border-strong)"]);
    }
    // KIN-676: the panel's own frame is transparent; on dark it takes --float-edge (calmOverlays.test.ts).
    for (const sel of [".menu", ".popover", ".dialog"]) expect([sel, decl(sel, "border")]).toEqual([sel, "1px solid transparent"]);
    // A transparent frame, which forced colours draw.
    expect(decl(".tooltip", "border")).toBe("1px solid transparent");
  });

  it("leaves the chat composer's text at the body size and without a well (its frame is the composer)", () => {
    expect([decl(".composer-text", "font-size"), decl(".composer-text", "line-height"), decl(".composer-text", "box-shadow")]).toEqual([
      "var(--size-read)",
      "var(--leading-read)",
      "none",
    ]);
  });

  // KIN-558: a long tab title never squeezes the close button under the 24 px of axe's target-size rule.
  it("keeps the open-tab close button from shrinking", () => {
    expect(decl(".wb-tab-close", "flex")).toBe("none");
    for (const side of ["width", "height"]) expect(parseFloat(decl(".wb-tab-close", side) ?? "0")).toBeGreaterThanOrEqual(24);
  });

  it("KIN-635: makes the open-tab close button a touch target under a coarse pointer", () => {
    for (const side of ["width", "height"]) expect(decl(".wb-tab-close", side, "@media (pointer: coarse)")).toBe("var(--tap)");
  });

  // What stands under the desk's lazy feed (the files, the tracker's actions) must not be seen before the feed is there:
  // the feed pushes it down when it comes, and `make test-visual` counts that shift. An open dialog stays rendered.
  it("KIN-635: keeps what stands under the desk's tabs out of sight while the feed loads", () => {
    const rule = find(".wb-desk > .tabs:has(.wb-feed-wait) ~ :not(:has(dialog[open]))");
    // In the desk's own sheet: below 1024 px the desk is drawn without the workbench frame and its stylesheet.
    expect(rule.map((r) => [r.file, r.decls.display])).toEqual([["features/workbench/taskDesk.css", "none"]]);
    const desk = readFileSync(`${src}/features/workbench/TaskDesk.tsx`, "utf8");
    expect(desk).toContain('import "./taskDesk.css";');
    expect(desk).toContain('<div className="wb-feed-wait">');
  });

});
