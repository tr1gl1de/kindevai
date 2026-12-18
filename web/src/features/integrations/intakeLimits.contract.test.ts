import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import { POLL_SECONDS } from "./intakeLimits";

// KIN-409 AC 1: written by internal/integrations/domain/intake_limits_test.go (go test -update).
const golden = JSON.parse(
  readFileSync(join(dirname(fileURLToPath(import.meta.url)), "../../../../internal/integrations/domain/testdata/intake_limits.golden.json"), "utf8"),
) as Record<string, number>;

describe("intake poll interval matches the backend validation (KIN-409 AC 1)", () => {
  it("has the server's range and default", () => {
    expect({ pollSecondsMin: POLL_SECONDS.min, pollSecondsMax: POLL_SECONDS.max, pollSecondsDefault: POLL_SECONDS.default }).toEqual(golden);
  });
});
