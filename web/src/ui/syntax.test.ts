// KIN-483 review: the highlighter's budgets. Some grammars are quadratic on long runs of one kind of character (java,
// ini, typescript: about a second on 20 000 characters), so canHighlight refuses long lines and long runs, and every
// grammar must stay fast on the worst input the budgets still allow.
import { describe, expect, it } from "vitest";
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

/** The fastest of two runs: one pause of a shared runner is not the grammar's time (KIN-493). */
async function fastest(code: string, language: string) {
  let best = Infinity;
  for (let i = 0; i < 2; i++) {
    const start = performance.now();
    const tree = await highlight(code, language);
    best = Math.min(best, performance.now() - start);
    expect(tree).toBeDefined();
  }
  return best;
}

/** Inputs at the budgets: 20 000 characters, lines of the longest allowed length, runs of the longest allowed length. */
const worst = (unit: string) => {
  const run = unit.repeat(Math.ceil(MAX_HIGHLIGHT_RUN / unit.length)).slice(0, MAX_HIGHLIGHT_RUN);
  const line = (run + " ").repeat(Math.floor(MAX_HIGHLIGHT_LINE / (run.length + 1)));
  return Array(20).fill(line).join("\n").slice(0, 20_000);
};
const UNITS = ["a", "_", "1", "a1", "Aa", '"', "'", "`", "/", "*", "-", "<", "(", "{", "\\", "#", "$", ":", "."];

describe("every grammar within the budgets", () => {
  it.each(GRAMMAR_NAMES)("%s stays fast on the worst allowed input", async (language) => {
    // Load the grammar first: the time is the parse, not the chunk.
    await highlight("x", language);
    const slow: string[] = [];
    for (const unit of UNITS) {
      const code = worst(unit);
      expect(canHighlight(code, language)).toBe(true);
      const ms = await fastest(code, language);
      // Measured at most ~150 ms here (cpp); the quadratic cases took 200–1300 ms on runs of 20 000 (KIN-493: generous).
      if (ms > 600) slow.push(`${JSON.stringify(unit)}: ${Math.round(ms)} ms`);
    }
    expect(slow).toEqual([]);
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
