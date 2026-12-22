// @vitest-environment node
// KIN-483 review: the highlighter's budgets. Some grammars are quadratic on long runs of one kind of character (java,
// ini, typescript: about a second on 20 000 characters), so canHighlight refuses long lines and long runs, and every
// grammar must stay fast on the worst input the budgets still allow.
import { createLowlight } from "lowlight";
import { describe, expect, it } from "vitest";
import { cpuCost } from "../test/cpuCost";
import { GRAMMAR_NAMES, HIGHLIGHT_THROTTLE_MS, MAX_HIGHLIGHT_LINE, MAX_HIGHLIGHT_RUN, canHighlight, highlight, nextHighlightDelay, retrying } from "./syntax";

describe("canHighlight", () => {
  it("refuses a line over the line budget", () => {
    expect(canHighlight("a ".repeat(MAX_HIGHLIGHT_LINE / 2), "js")).toBe(true);
    expect(canHighlight("a ".repeat(MAX_HIGHLIGHT_LINE / 2) + "b", "js")).toBe(false);
    expect(canHighlight("x\n" + "a ".repeat(MAX_HIGHLIGHT_LINE) + "\ny", "js")).toBe(false);
  });

  it("refuses a run of word characters or of one character over the run budget", () => {
    expect(canHighlight("a".repeat(MAX_HIGHLIGHT_RUN), "js")).toBe(true);
    expect(canHighlight("a".repeat(MAX_HIGHLIGHT_RUN + 1), "js")).toBe(false);
    expect(canHighlight("x = " + "a1_".repeat(MAX_HIGHLIGHT_RUN), "js")).toBe(false);
    expect(canHighlight('"'.repeat(MAX_HIGHLIGHT_RUN + 1), "js")).toBe(false);
    expect(canHighlight("-".repeat(MAX_HIGHLIGHT_RUN + 1), "js")).toBe(false);
    // A run is broken by any other character.
    expect(canHighlight(("a".repeat(MAX_HIGHLIGHT_RUN) + " ").repeat(4), "js")).toBe(true);
  });
});

/** Inputs at the budgets: 20 000 characters, lines of the longest allowed length, runs of the longest allowed length. */
const worst = (unit: string) => {
  const run = unit.repeat(Math.ceil(MAX_HIGHLIGHT_RUN / unit.length)).slice(0, MAX_HIGHLIGHT_RUN);
  const line = (run + " ").repeat(Math.floor(MAX_HIGHLIGHT_LINE / (run.length + 1)));
  return Array(20).fill(line).join("\n").slice(0, 20_000);
};
const UNITS = ["a", "_", "1", "a1", "Aa", '"', "'", "`", "/", "*", "-", "<", "(", "{", "\\", "#", "$", ":", "."];

/**
 * The most a grammar may cost on a worst input, in units of CPU time (test/cpuCost, KIN-625): not wall-clock time, so the
 * load of the machine does not decide. The slowest real one (cpp) costs about 2; 8 is about 600 ms of an idle core.
 */
const LIMIT = 8;

/** The first worst input that `parse` is too slow on; one is enough, and a hopeless grammar fails at once. */
async function slowOn(parse: (code: string) => unknown) {
  for (const unit of UNITS) {
    const code = worst(unit);
    const cost = await cpuCost(async () => expect(await parse(code)).toBeDefined(), LIMIT);
    if (cost > LIMIT) return `${JSON.stringify(unit)}: ${cost.toFixed(1)} units`;
  }
  return undefined;
}

// The test's own timeout is wall-clock time, so it is wide: on a loaded machine the same CPU time takes several times longer.
describe("every grammar within the budgets", { timeout: 120_000 }, () => {
  it.each(GRAMMAR_NAMES)("%s stays fast on the worst allowed input", async (language) => {
    // Load the grammar first: the time is the parse, not the chunk.
    await highlight("x", language);
    for (const unit of UNITS) expect(canHighlight(worst(unit), language)).toBe(true);
    expect(await slowOn((code) => highlight(code, language))).toBeUndefined();
  });

  // The other side of the measure: a grammar that backtracks on a long run must not pass it.
  it("would fail a grammar that backtracks", async () => {
    const low = createLowlight({ bad: () => ({ contains: [{ scope: "string", begin: /a*a*a*b/ }] }) });
    expect(await slowOn((code) => low.highlight("bad", code))).toMatch(/^"a": /);
  });
});

describe("retrying", () => {
  it("keeps a loaded value and tries a failed load again", async () => {
    let calls = 0;
    const load = retrying(async () => {
      calls += 1;
      if (calls === 1) throw new Error("offline");
      return calls;
    });
    await expect(load()).rejects.toThrow("offline");
    await expect(load()).resolves.toBe(2);
    await expect(load()).resolves.toBe(2);
    expect(calls).toBe(2);
  });
});

describe("nextHighlightDelay", () => {
  it("waits at least the throttle between passes, and longer after a slow pass", () => {
    expect(nextHighlightDelay(Infinity, 0)).toBe(0);
    expect(nextHighlightDelay(20, 5)).toBe(HIGHLIGHT_THROTTLE_MS - 20);
    // A pass that took 100 ms keeps the main thread at most a fifth busy: the next one waits 400 ms after it.
    expect(nextHighlightDelay(20, 100)).toBe(380);
    expect(nextHighlightDelay(1000, 100)).toBe(0);
  });
});
