// KIN-481 review: how often the requests are read — never without a decision store, backing off after failures.
import { describe, expect, it } from "vitest";
import { ApiError } from "../../api/client";
import { decisionsPollMs, DECISIONS_POLL_MS, MAX_DECISIONS_POLL_MS } from "./api";

const off = new ApiError(503, "decisions_unavailable");

describe("decisionsPollMs", () => {
  it("reads every 5 s while the task works or a request is open, not otherwise", () => {
    expect(decisionsPollMs({ live: true, open: false, error: null, failures: 0 })).toBe(DECISIONS_POLL_MS);
    expect(decisionsPollMs({ live: false, open: true, error: null, failures: 0 })).toBe(DECISIONS_POLL_MS);
    expect(decisionsPollMs({ live: false, open: false, error: null, failures: 0 })).toBe(false);
  });

  it("stops when the server has no decision requests", () => {
    expect(decisionsPollMs({ live: true, open: true, error: off, failures: 1 })).toBe(false);
  });

  it("backs off after failures, doubling up to a minute", () => {
    const err = new ApiError(500, "internal");
    expect(decisionsPollMs({ live: true, open: false, error: err, failures: 1 })).toBe(10_000);
    expect(decisionsPollMs({ live: true, open: false, error: err, failures: 2 })).toBe(20_000);
    expect(decisionsPollMs({ live: true, open: false, error: err, failures: 9 })).toBe(MAX_DECISIONS_POLL_MS);
  });
});
