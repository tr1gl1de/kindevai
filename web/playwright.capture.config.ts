import { defineConfig } from "@playwright/test";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { DEMO_NOW } from "./e2e/support/demo";

// KIN-166: the presentation kit. `make demo-capture` builds the binary; Playwright starts it on its own fresh demo seed
// (data/capture, pinned to DEMO_NOW like the visual suite, so the kit is the same on every run) and e2e/capture
// writes the framed screenshots and the core-flow recording into docs/demo/.

const web = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(web, "..");
const port = Number(process.env.KINDEV_PORT ?? "8080");
const baseURL = `http://127.0.0.1:${port}`;

export default defineConfig({
  testDir: "e2e/capture",
  testMatch: "**/*.capture.ts",
  outputDir: "test-results/capture",
  forbidOnly: !!process.env.CI,
  retries: 0,
  // One after the other: the recording runs last, as it adds a task the screenshots must not show.
  workers: 1,
  timeout: 300_000,
  reporter: [["list"]],
  globalSetup: "./e2e/support/global-setup.ts",
  expect: { timeout: 15_000 },
  // actionTimeout: a missing element fails the step instead of waiting for the test's whole budget.
  use: { baseURL, timezoneId: "UTC", reducedMotion: "reduce", trace: "retain-on-failure", actionTimeout: 15_000 },
  webServer: {
    // A demo directory only: --reset refuses to remove anything the demo seed did not create.
    command: `"${path.join(repo, "bin", "ai-platform")}" demo --reset --now ${DEMO_NOW} --addr 127.0.0.1:${port} --data-dir "${path.join(repo, "data", "capture")}"`,
    url: `${baseURL}/api/health`,
    reuseExistingServer: false,
    timeout: 180_000,
    stdout: "ignore",
    stderr: "pipe",
    gracefulShutdown: { signal: "SIGTERM", timeout: 10_000 },
  },
});
