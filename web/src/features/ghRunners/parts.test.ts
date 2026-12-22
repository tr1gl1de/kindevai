import { describe, expect, it } from "vitest";
import { createI18n, loadFullCatalogue } from "../../i18n";
async function words() {
  const i18n = await createI18n({ lng: "en" });
  await loadFullCatalogue(i18n);
  return i18n;
}
import { reasonTexts } from "./parts";
import { defaultPolicy } from "./policy";

// KIN-588: a threshold of 0 means "not set"; the return then falls back to the pause threshold (governor domain).
describe("why a runner is paused, with thresholds that are not set", () => {
  const p = defaultPolicy();

  it("names the pause thresholds as the return ones when the return has none", async () => {
    const i18n = await words();
    const texts = reasonTexts(i18n.t, "en", "cpu_pressure", { ...p, recovery: { ...p.recovery, cpuBelowPercent: 0, memoryAvailableAbovePercent: 0 } });
    expect(texts!.resume).toBe("It resumes by itself when CPU stays below 85% and free memory a little above 20% for 5 min; one runner starts every 1 min.");
  });

  it("leaves out what is not checked at all", async () => {
    const i18n = await words();
    const policy = {
      ...p,
      suspend: { ...p.suspend, cpuAbovePercent: 0, memoryAvailableBelowPercent: 0 },
      recovery: { ...p.recovery, cpuBelowPercent: 0, memoryAvailableAbovePercent: 30 },
      disk: { minFreeBytes: 0 },
    };
    expect(reasonTexts(i18n.t, "en", "cpu_pressure", policy)!.resume).toBe(
      "It resumes by itself when free memory above 30% for 5 min; one runner starts every 1 min.",
    );
    for (const reason of ["cpu_pressure", "memory_pressure", "disk_pressure"]) {
      expect(reasonTexts(i18n.t, "en", reason, policy)!.why).not.toMatch(/\b0\s?%|below 0|above 0/);
    }
  });
});
