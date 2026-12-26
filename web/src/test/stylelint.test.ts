// @vitest-environment node
// KIN-66: a broken stylesheet must fail `npm run lint` (and so `make lint` and CI). Twice a parallel merge dropped a
// closing brace from styles.css; the Vite build still passed while every rule after it was silently swallowed.
import { fileURLToPath } from "node:url";
import stylelint from "stylelint";

const webRoot = fileURLToPath(new URL("../../", import.meta.url));
const configFile = `${webRoot}stylelint.config.mjs`;

async function lintCode(code: string) {
  const { results } = await stylelint.lint({ code, codeFilename: "fixture.css", configFile });
  return results[0]!;
}

describe("stylesheet lint", () => {
  it("fails on an unbalanced brace", async () => {
    const result = await lintCode(".a { color: red;\n\n.b { color: blue; }\n");

    expect(result.errored).toBe(true);
    expect(result.warnings.map((w) => w.rule)).toContain("CssSyntaxError");
  });

  it("fails on a stray closing brace", async () => {
    const result = await lintCode(".a { color: red; }\n}\n.b { color: blue; }\n");

    expect(result.errored).toBe(true);
  });

  it("accepts a well-formed stylesheet", async () => {
    const result = await lintCode(".a { color: red; }\n.b { color: blue; }\n");

    expect(result.errored).toBe(false);
  });

  // KIN-269: spacing, radii, motion and layers come from the tokens of styles/tokens.css.
  it.each([
    "margin: 10px",
    "margin: -6px 0",
    "padding: var(--space-8) 1rem",
    "padding-inline-start: 1.25em",
    "gap: 4px",
    "gap: 8PX",
    "margin-top: 1lh",
    "padding: 2vw",
    "border-radius: 4px",
    "border-radius: 50%",
    "z-index: 20",
    "transition: color 120ms var(--ease-move)",
    "transition: color var(--motion-fast) ease-out",
    "transition: color var(--motion-fast) cubic-bezier(0, 0, 1, 1)",
    "animation: spin 0.8s linear infinite",
    "animation-duration: 2s",
    "animation: blink var(--motion-slow) step-end infinite",
  ])("refuses a value past the tokens: %s", async (declaration) => {
    const result = await lintCode(`.a {\n  ${declaration};\n}\n`);

    expect(result.warnings.map((w) => w.rule)).toEqual(["declaration-property-value-disallowed-list"]);
  });

  it.each([
    "font-weight: var(--weight-label)",
    "font-weight: inherit",
    "font: inherit",
    "margin: 0 auto",
    "margin: calc(-1 * var(--space-8)) 0",
    "padding: var(--space-4) var(--space-12)",
    "padding: calc(var(--space-16) + var(--safe-bottom))",
    "gap: var(--hairline)",
    "border-radius: var(--radius) var(--radius) 0 0",
    "z-index: var(--z-dialog)",
    "z-index: -1",
    "transition: color var(--motion-fast) var(--ease-move)",
    "transition: none",
    "animation: spin var(--motion-spin) linear infinite",
    "animation: pulse calc(var(--motion-slow) * 5) var(--ease-move) infinite alternate",
  ])("accepts %s", async (declaration) => {
    expect((await lintCode(`.a {\n  ${declaration};\n}\n`)).warnings).toEqual([]);
  });

  // KIN-573: a weight is one of the roles, by itself: no number, keyword, arithmetic or fallback gets past.
  it.each([
    "font-weight: 600",
    "font-size: 15px",
    "font-size: 0.9em",
    "font-family: Georgia, serif",
    "font-weight: 400",
    "font-weight: bold",
    "font-weight: normal",
    "font-weight: bolder",
    "font-weight: calc(600)",
    "font-weight: calc(var(--weight-label) + 100)",
    "font-weight: var(--x, 600)",
    "font-weight: var(--weight-label, 600)",
    "font-weight: var(--x)",
    "font: 700 14px sans-serif",
    "font: bold 14px sans-serif",
  ])("takes a weight only from a role: %s", async (declaration) => {
    const result = await lintCode(`.a {\n  ${declaration};\n}\n`);

    expect(result.warnings.map((w) => w.rule)).toEqual(["declaration-property-value-allowed-list"]);
  });

  it("passes for every stylesheet under src", async () => {
    const { errored, results } = await stylelint.lint({ files: `${webRoot}src/**/*.css`, configFile });

    const problems = results.flatMap((r) => r.warnings.map((w) => `${r.source}:${w.line} ${w.text}`));
    expect(problems).toEqual([]);
    expect(errored).toBe(false);
    expect(results.length).toBeGreaterThan(0);
  });
});
