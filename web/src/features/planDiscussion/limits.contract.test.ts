import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import { LIMIT_KEYS, LIMIT_RANGES } from "./limits";

// KIN-408 criterion 1: the sliders offer exactly the ranges DiscussionLimits.Validate accepts and its defaults, pinned
// by a Go golden file (internal/workflow/domain/testdata/discussion_limits.golden.json, TestDiscussionLimitsContract).
const golden = JSON.parse(
  readFileSync(join(dirname(fileURLToPath(import.meta.url)), "../../../../internal/workflow/domain/testdata/discussion_limits.golden.json"), "utf8"),
) as unknown;

describe("plan discussion limit ranges (KIN-408)", () => {
  it("criterion 1: min, max, step and default equal the Go validation", () => {
    expect(LIMIT_RANGES).toEqual(golden);
    expect([...LIMIT_KEYS].sort()).toEqual(Object.keys(golden as object).sort());
  });
});
