import { describe, expect, it } from "vitest";
import { formatGib } from "./limits";

const GiB = 2 ** 30;

describe("formatGib (KIN-415: one unit for every runner and machine size)", () => {
  it("reads zero, sub-GiB and large sizes in GiB", () => {
    expect(formatGib(0, "en", "GiB")).toBe("0 GiB");
    expect(formatGib(512 * 2 ** 20, "en", "GiB")).toBe("0.5 GiB");
    expect(formatGib(0.25 * GiB, "en", "GiB")).toBe("0.25 GiB");
    expect(formatGib(1536 * GiB, "en", "GiB")).toBe("1,536 GiB");
  });
  it("uses the Russian unit and decimal comma", () => {
    expect(formatGib(1.5 * GiB, "ru", "ГиБ").replace(/\u00a0/g, " ")).toBe("1,5 ГиБ");
  });
});
