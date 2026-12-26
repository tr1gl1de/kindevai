// @vitest-environment node
// KIN-68, KIN-269: styles.css imports the base (styles/: tokens, layout, shared components) in cascade order; each feature's rules live next to it in
// features/<context>/<context>.css, imported by that feature's components. The bundle keeps import order, so the
// base must be imported before anything that pulls in a feature stylesheet: feature rules then follow the base
// rules they refine, as they did in the single stylesheet.
import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { fileURLToPath } from "node:url";
import { parse } from "postcss";
import { baseCss, baseParts } from "./baseCss";

const src = fileURLToPath(new URL("../", import.meta.url));

function files(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) =>
    e.isDirectory() ? files(join(dir, e.name)) : [join(dir, e.name)],
  );
}

const all = files(src).map((f) => relative(src, f).replaceAll("\\", "/"));
const sources = all.filter((f) => /\.tsx?$/.test(f) && !/\.test\.tsx?$/.test(f));
// The classes of each outermost selector of a stylesheet (nested rules count for their parent; @media rules are
// looked into).
function selectorClasses(css: string): { selector: string; classes: string[] }[] {
  const out: { selector: string; classes: string[] }[] = [];
  const stack: boolean[] = []; // per open block: is it inside a style rule
  let head = "";
  for (const ch of css.replace(/\/\*[\s\S]*?\*\//g, "")) {
    if (ch === "{") {
      const inRule = stack.includes(true);
      const atRule = head.trim().startsWith("@");
      if (!inRule && !atRule) {
        for (const sel of head.split(",")) {
          const classes = [...sel.matchAll(/\.([A-Za-z][\w-]*)/g)].map((m) => m[1]!);
          if (classes.length > 0) out.push({ selector: sel.trim(), classes });
        }
      }
      stack.push(inRule || !atRule);
      head = "";
    } else if (ch === "}") {
      stack.pop();
      head = "";
    } else if (ch === ";") {
      head = "";
    } else {
      head += ch;
    }
  }
  return out;
}

const imports = (file: string) =>
  [...readFileSync(join(src, file), "utf8").matchAll(/^import\s+(?:[^"']*from\s+)?["']([^"']+)["']/gm)].map((m) => m[1]!);

describe("stylesheets", () => {
  it("imports the base stylesheet before anything else", () => {
    expect(imports("main.tsx")[0]).toBe("./styles.css");
  });

  // KIN-269: a part nobody imports would silently style nothing; tokens come first, every other part uses them.
  it("imports every part of the base once, tokens first, and holds no rules itself", () => {
    expect(baseParts[0]).toBe("styles/tokens.css");
    expect([...baseParts].sort()).toEqual(all.filter((f) => f.startsWith("styles/")).sort());
    const index = readFileSync(join(src, "styles.css"), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
    expect(index.replace(/@import "[^"]+";/g, "").trim()).toBe("");
  });

  // KIN-269: the browser drops a declaration with an unknown token without a word (e.g. the former --space).
  it("uses only custom properties that are declared", () => {
    const sheets = [["styles.css", baseCss()] as const, ...all.filter((f) => /^features\/.*\.css$/.test(f)).map((f) => [f, readFileSync(join(src, f), "utf8")] as const)];
    const declared = new Set(sheets.flatMap(([, css]) => [...css.matchAll(/(--[\w-]+)\s*:/g)].map((m) => m[1]!)));
    const inCode = sources.map((f) => readFileSync(join(src, f), "utf8")).join("\n");
    const unknown = sheets.flatMap(([f, css]) =>
      [...css.replace(/\/\*[\s\S]*?\*\//g, "").matchAll(/var\((--[\w-]+)\s*(,)?/g)]
        .filter((m) => !m[2] && !declared.has(m[1]!) && !inCode.includes(`"${m[1]}"`))
        .map((m) => `${f} ${m[1]}`),
    );
    expect([...new Set(unknown)]).toEqual([]);
  });

  it("keeps feature stylesheets inside their feature and imports each one there", () => {
    const sheets = all.filter((f) => f.endsWith(".css") && f !== "styles.css" && !/^(styles|gallery)\//.test(f));
    expect(sheets.length).toBeGreaterThan(0);
    for (const sheet of sheets) {
      const [, feature, name] = sheet.match(/^features\/([^/]+)\/([^/]+)$/) ?? [];
      expect(feature, `${sheet} is not under features/<context>/`).toBeDefined();
      const importers = sources.filter((f) => imports(f).includes(`./${name}`) && f.startsWith(`features/${feature}/`));
      expect(importers, `${sheet} is not imported by its feature`).not.toEqual([]);
      const outside = sources.filter((f) => !f.startsWith(`features/${feature}/`) && imports(f).some((i) => i.endsWith(`/${name}`)));
      expect(outside, `${sheet} is imported from outside its feature`).toEqual([]);
    }
  });

  it("puts a feature class in every selector of a feature stylesheet", () => {
    const sheets = all.filter((f) => /^features\/[^/]+\/[^/]+\.css$/.test(f));
    const code = sources.map((f) => [f, readFileSync(join(src, f), "utf8")] as const); // read once: there are hundreds of selectors
    for (const sheet of sheets) {
      const feature = sheet.split("/")[1]!;
      const others = code.filter(([f]) => !f.startsWith(`features/${feature}/`));
      const outside = (cls: string) => {
        const used = new RegExp(`className=[^>]*(?<![\\w-])${cls}(?![\\w-])`);
        return others.some(([, text]) => text.includes(cls) && used.test(text));
      };
      for (const { selector, classes } of selectorClasses(readFileSync(join(src, sheet), "utf8"))) {
        expect(classes.some((c) => !outside(c)), `${selector} in ${sheet} styles only classes used outside ${feature}; move it to src/styles/`).toBe(true);
      }
    }
  });

  // KIN-339: a rule whose class nothing names any more styles nothing. `tone-${tone}` names every class it begins.
  it("has no class that no component uses", () => {
    const code = sources.map((f) => readFileSync(join(src, f), "utf8")).join("\n") + readFileSync(join(src, "../index.html"), "utf8");
    const begun = [...code.matchAll(/([A-Za-z][\w-]*-)\$\{/g)].map((m) => m[1]!);
    const unused = all.filter((f) => f.endsWith(".css")).flatMap((sheet) =>
      [...new Set(selectorClasses(readFileSync(join(src, sheet), "utf8")).flatMap((s) => s.classes))]
        .filter((c) => !new RegExp(`(?<![\\w-])${c}(?![\\w-])`).test(code) && !begun.some((b) => c.startsWith(b)))
        .map((c) => `${sheet} .${c}`),
    );
    expect(unused).toEqual([]);
  });

  // KIN-340: 144 rules repeated another one when the atomic build began. What two places need has a shared class
  // (styles/arrange.css, the sheets of ui/); lower the number when more of them go.
  it("repeats no more rules of three and more declarations than it did", () => {
    const seen = new Map<string, string[]>();
    for (const sheet of all.filter((f) => f.endsWith(".css"))) {
      for (const [, selector, body] of readFileSync(join(src, sheet), "utf8").replace(/\/\*[\s\S]*?\*\//g, "").matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
        const declared = body!.split(";").map((d) => d.trim()).filter(Boolean).sort();
        if (declared.length >= 3) seen.set(declared.join(";"), [...(seen.get(declared.join(";")) ?? []), `${sheet} ${selector!.trim()}`]);
      }
    }
    const copies = [...seen.values()].filter((where) => where.length > 1);
    const extra = copies.reduce((n, where) => n + where.length - 1, 0);
    expect(extra > 31 ? copies.map((where) => where.join(" = ")) : []).toEqual([]);
  });

  // KIN-122: an unclosed `{` turns the rules after it into nested rules of that selector, so they silently apply only
  // inside it. Native nesting is not a style used here; list a deliberate nested rule as "<sheet> <parent> <child>".
  it("has no style rule nested inside another style rule", () => {
    const allowed = new Set<string>([]);
    const sheets = all.filter((f) => f.endsWith(".css"));
    const nested = sheets.flatMap((sheet) =>
      nestedRules(readFileSync(join(src, sheet), "utf8"))
        .map(({ parent, child }) => `${sheet} ${parent} ${child}`)
        .filter((n) => !allowed.has(n)),
    );
    expect(nested).toEqual([]);
  });

  // KIN-109: before KIN-68 these accents sat in sheets bundled ahead of the base, so the base .badge/.card border
  // shorthand always won. Feature sheets now follow the base, so the accents render; keep them declared.
  it.each([
    ["features/planDiscussion/planDiscussion.css", ".discussion-revision-current", "border: 2px solid var(--accent)"],
    ["features/planDiscussion/planDiscussion.css", ".discussion-status", "display: inline-flex"],
    // KIN-122: these were nested under .policy-rules, so they never applied where their classes are used.
    ["features/integrations/integrations.css", ".code-value", "font-family: var(--font-mono)"],
    ["features/integrations/integrations.css", ".repo-github", "display: grid"],
  ])("%s gives %s the accent %s", (sheet, selector, declaration) => {
    expect(declarations(readFileSync(join(src, sheet), "utf8"), selector)).toContain(declaration);
  });
});

// The style rules opened inside another style rule (at-rules such as @media are transparent), with the selector of
// the innermost enclosing style rule; an unmatched `}` or a block left open at the end of the sheet is reported too.
// Strings and url(...) are blanked first so braces inside them do not count.
function nestedRules(css: string): { parent: string; child: string }[] {
  const out: { parent: string; child: string }[] = [];
  const stack: (string | null)[] = []; // per open block: its selector, or null for an at-rule
  let head = "";
  const text = css
    .replace(/\/\*[\s\S]*?\*\//g, "")
    .replace(/"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'/g, '""')
    .replace(/url\([^)]*\)/g, "url()");
  for (const ch of text) {
    if (ch === "{") {
      const sel = head.trim().replace(/\s+/g, " ");
      const atRule = sel.startsWith("@");
      const parent = [...stack].reverse().find((s) => s !== null);
      if (!atRule && parent != null) out.push({ parent, child: sel });
      stack.push(atRule ? null : sel);
      head = "";
    } else if (ch === "}") {
      if (stack.length === 0) out.push({ parent: "<top level>", child: "<unmatched }>" });
      stack.pop();
      head = "";
    } else if (ch === ";") {
      head = "";
    } else {
      head += ch;
    }
  }
  for (const open of stack) out.push({ parent: open ?? "<at-rule>", child: "<unclosed>" });
  return out;
}

// The declarations of the top-level rules whose selector list contains exactly `selector`.
function declarations(css: string, selector: string): string[] {
  const out: string[] = [];
  for (const m of css.replace(/\/\*[\s\S]*?\*\//g, "").matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    if (m[1]!.split(",").some((s) => s.trim() === selector)) {
      out.push(...m[2]!.split(";").map((d) => d.trim().replace(/\s+/g, " ")).filter(Boolean));
    }
  }
  return out;
}

// KIN-186, KIN-585: every disclosure is ui/Disclosure, so one set of rules gives it its chevron, its open state, its
// hover, focus, 44 px on touch and what paper and reduced motion get.
describe("disclosure", () => {
  const css = (name: string) => readFileSync(join(src, name), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
  const blocks = css("styles/blocks.css");
  const ruleBodies = (selector: string) =>
    [...blocks.matchAll(/([^{}]+)\{([^{}]*)\}/g)]
      .filter((m) => m[1]!.split(",").map((s) => s.trim().replace(/\s+/g, " ")).includes(selector))
      .map((m) => m[2]!)
      .join(";");

  it("has a chevron that turns, a hover and a focus state, and no triangle of the browser", () => {
    expect(ruleBodies(".disclosure > summary")).toMatch(/list-style:\s*none/);
    expect(ruleBodies(".disclosure[open] > summary > .disclosure-chevron")).toMatch(/transform:\s*rotate/);
    expect(ruleBodies(".disclosure > summary:hover")).toMatch(/background/);
    expect(ruleBodies(".disclosure > summary:focus-visible")).toMatch(/outline/);
  });

  it("is 44 px high on touch and on a narrow screen", () => {
    expect(blocks).toMatch(/@media \(pointer: coarse\), \(max-width: 767\.98px\) \{\s*\.disclosure > summary \{\s*min-height: var\(--tap\)/);
  });

  it("shows what is folded on paper, and fades in by opacity alone, which reduced motion switches off", () => {
    expect(blocks).toMatch(/@media print \{\s*\.disclosure::details-content \{[^}]*content-visibility: visible/);
    expect(ruleBodies(".disclosure[open] > .disclosure-body")).toMatch(/animation:\s*disclosure-in/);
    expect(css("styles/motion.css")).toMatch(/\* \{\s*animation: none !important/);
  });
});

// KIN-693: the segmented control has one owner; no import order decides what it looks like.
describe("the segmented control's base rules", () => {
  // Every sheet, not the base alone. A rule is the control's own when it names the control and does not start with the
  // class of a place that arranges it (`.home-views .segments`); `:root .segments` or `:where(.segments)` is own too.
  const CONTROL = /\.segment(s|ed|ed-fill)(?![\w-])/;
  const PLACED = /^\.(?!segment(s|ed|ed-fill)(?![\w-]))[\w-]+/;
  const own: { sheet: string; key: string }[] = [];
  for (const sheet of all.filter((f) => f.endsWith(".css"))) {
    parse(readFileSync(join(src, sheet), "utf8")).walkRules((rule) => {
      const media = rule.parent?.type === "atrule" && "params" in rule.parent ? String(rule.parent.params) : "";
      for (const selector of rule.selectors.filter((s) => CONTROL.test(s) && !PLACED.test(s)))
        rule.walkDecls((d) => void own.push({ sheet, key: `${media} ${selector.replace(/\s+/g, " ")} ${d.prop}` }));
    });
  }

  it("live in exactly one sheet", () => {
    expect([...new Set(own.map((r) => r.sheet))]).toEqual(["styles/segmented.css"]);
  });

  it("never set a property twice for one selector", () => {
    expect(own.filter((r, i) => own.findIndex((o) => o.key === r.key) !== i)).toEqual([]);
  });
});
