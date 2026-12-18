import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import { PARALLEL_RANGE, parallelRange } from "./parallel";

// KIN-408 criterion 1: the parallel-step slider offers exactly what the runner domain accepts, pinned by a Go golden
// file (internal/runners/domain/testdata/parallel_steps.golden.json, TestParallelStepsContract).
const golden = JSON.parse(
  readFileSync(join(dirname(fileURLToPath(import.meta.url)), "../../../../internal/runners/domain/testdata/parallel_steps.golden.json"), "utf8"),
) as unknown;

describe("parallel-step range (KIN-408)", () => {
  it("criterion 1: min, max and step equal the Go validation", () => {
    expect(PARALLEL_RANGE).toEqual(golden);
  });

  it("KIN-537: the range follows the ceiling the API reports, and falls back to the default", () => {
    expect(parallelRange(12).max).toBe(12);
    expect(parallelRange(undefined)).toEqual(PARALLEL_RANGE);
    expect(parallelRange(0)).toEqual(PARALLEL_RANGE);
  });
});
