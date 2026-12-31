// The task's chat tells what a machine installed for a step, and what stopped an install, in the reader's language.
import { describe, expect, it } from "vitest";
import type { DiscussionMessage } from "../../api/types";
import { createI18n, loadFullCatalogue } from "../../i18n";
import { noticeText } from "../planDiscussion/DiscussionPanel";

const sha = "9f".repeat(32);
const note = (notice: DiscussionMessage["notice"], details: Record<string, string>) =>
  ({ role: "system", notice, text: "server text", details }) as DiscussionMessage;
const installed = note("sdk_installed", { sdk: "go", version: "1.24.0", source: "go.dev", sha256: sha, runner: "r7", step: "api" });
const failed = note("sdk_install_failed", { sdk: "node", version: "", code: "network_profile", runner: "r7", step: "web" });

describe("SDK install notes of the task's chat", () => {
  it.each([
    ["en", `Machine r7 did not have Go 1.24.0 and installed it for step api. Downloaded from go.dev, SHA-256 ${sha}.`,
      "Machine r7 could not install Node.js for step web. The machine's network profile cannot be applied to the download: a strict profile needs its proxy. Fix the profile on the machine's page, then restart the Kindevai program there."],
    ["ru", `На машине r7 не было Go 1.24.0: она установила его для шага api. Источник: go.dev, SHA-256 ${sha}.`,
      "Машина r7 не смогла установить Node.js для шага web. Сетевой профиль машины нельзя применить к загрузке: строгому профилю нужен его прокси. Исправьте профиль на странице машины, затем перезапустите на ней программу Kindevai."],
  ] as const)("reads in %s", async (lng, done, stopped) => {
    const i18n = await createI18n({ lng });
    await loadFullCatalogue(i18n);
    expect(noticeText(i18n.t, installed)).toBe(done);
    expect(noticeText(i18n.t, failed)).toBe(stopped);
  });

  it("names no SDK the platform does not install and falls back to the general failure", async () => {
    const i18n = await createI18n({ lng: "en" });
    await loadFullCatalogue(i18n);
    const said = noticeText(i18n.t, note("sdk_install_failed", { sdk: "sdk", version: "", code: "made_up", runner: "r7", step: "web" }));
    expect(said).toMatch(/^Machine r7 could not install an SDK for step web\. The program's log on the machine has the details/);
    expect(said).not.toContain("server text");
  });
});
