import { describe, expect, it } from "vitest";
import { newRequestKey } from "./requestKey";

describe("newRequestKey (KIN-397)", () => {
  it("is 32 hex digits the server takes, and new each time", () => {
    const a = newRequestKey();
    expect(a).toMatch(/^[0-9a-f]{32}$/);
    expect(newRequestKey()).not.toBe(a);
  });
});
