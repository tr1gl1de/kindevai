import { onTestFinished, vi } from "vitest";

/**
 * The reader looked at the page for a while (KIN-277): moves performance.now() on, which the approval page reads to tell
 * a decision from the second tap of a double tap. No waiting, and only for the running test.
 */
export function lookAtThePage(ms = 1000) {
  const now = performance.now.bind(performance);
  const spy = vi.spyOn(performance, "now").mockImplementation(() => now() + ms);
  onTestFinished(() => spy.mockRestore());
}
