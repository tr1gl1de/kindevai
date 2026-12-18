// KIN-412: what Playwright throws at a route handler that is still answering while its test ends — the context closes,
// the bodies it fetched are dropped, and the browser is gone. Only these mean "closing"; any other error is a bug.
const CLOSING = [
  /Response has been disposed/,
  /Target page, context or browser has been closed/,
  /Test ended/,
];

/** True for the errors of a page or context that is closing, false for anything else. */
export function isClosingError(e: unknown): boolean {
  const message = e instanceof Error ? e.message : typeof e === "string" ? e : "";
  return CLOSING.some((re) => re.test(message));
}
