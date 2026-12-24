import { defineConfig, type Project } from "@playwright/test";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { DEMO_NOW } from "./e2e/support/demo";
import { matrix, type Variant } from "./e2e/support/matrix";

// KIN-155: visual regression + accessibility suite over the demo dataset (KIN-154). `make test-visual` builds the
// binary and runs this in the pinned Playwright container (scripts/visual.sh, KIN-293), locally and in CI alike;
// Playwright starts the binary with a fresh demo seed and stops it afterwards.
// Baselines: e2e/__screenshots__/<project>/<screen>.png, one set for that container (no platform suffix). How to
// refresh them: .claude/rules/testing.md.

const web = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(web, "..");
const port = Number(process.env.KINDEV_PORT ?? "8080");
const baseURL = `http://127.0.0.1:${port}`;
const ci = !!process.env.CI;

function project(m: Variant): Project["use"] {
  return {
    viewport: m.viewport,
    isMobile: m.mobile,
    hasTouch: m.mobile,
    colorScheme: m.theme,
    locale: m.lang === "ru" ? "ru-RU" : "en-US",
  };
}

const desktopLightEn = matrix.find((m) => m.name === "desktop-light-en")!;

export default defineConfig({
  testDir: "e2e",
  testMatch: "**/*.e2e.ts",
  snapshotPathTemplate: "{testDir}/__screenshots__/{projectName}/{arg}{ext}",
  outputDir: "test-results",
  fullyParallel: true,
  forbidOnly: ci,
  retries: 0,
  workers: Number(process.env.VISUAL_WORKERS || (ci ? 3 : 2)),
  timeout: 60_000,
  reporter: ci ? [["list"], ["html", { open: "never", outputFolder: "playwright-report" }]] : [["list"]],
  globalSetup: ["./e2e/support/gallery-setup.ts", "./e2e/support/global-setup.ts"],
  expect: {
    timeout: 15_000,
    toHaveScreenshot: {
      animations: "disabled",
      caret: "hide",
      scale: "css",
      // Anti-aliasing noise only: a changed word is far above this (a ratio would let a whole word through on a
      // tall page).
      maxDiffPixels: 50,
    },
  },
  use: {
    baseURL,
    timezoneId: "UTC",
    reducedMotion: "reduce",
    deviceScaleFactor: 1,
    trace: "retain-on-failure",
  },
  projects: [
    ...matrix.map(
      (m): Project => ({
        name: m.name,
        testIgnore: "**/terminal.e2e.ts",
        use: project(m),
        metadata: m,
      }),
    ),
    // KIN-203: the runner terminal check, on the desktop, after every matrix project — opening a terminal raises an
    // alert that the other screens would show. `--project=terminal --no-deps` runs it alone.
    {
      name: "terminal",
      testMatch: "**/terminal.e2e.ts",
      dependencies: matrix.map((m) => m.name),
      use: project(desktopLightEn),
      metadata: desktopLightEn,
    },
  ],
  webServer: {
    // A demo directory only: --reset refuses to remove anything the demo seed did not create.
    // --now pins the seed to DEMO_NOW (where the suite stops the browser clock), so the dataset never moves (KIN-183: make demo
    // seeds relative to the wall clock).
    command: `"${path.join(repo, "bin", "ai-platform")}" demo --reset --now ${DEMO_NOW} --addr 127.0.0.1:${port} --data-dir "${path.join(repo, "data", "visual")}"`,
    url: `${baseURL}/api/health`,
    reuseExistingServer: false,
    timeout: 180_000,
    stdout: "ignore",
    stderr: "pipe",
    gracefulShutdown: { signal: "SIGTERM", timeout: 10_000 },
  },
});
