import { defineConfig } from "@playwright/test";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { DEMO_NOW } from "./e2e/support/demo";

// KIN-294: the pictures of the documentation site (e2e/docs), on their own demo seed in data/docs-shots, pinned to
// DEMO_NOW like the visual suite. `make docs-screenshots` writes the pictures, `make test-docs-shots` only checks that
// everything the guides point at exists. No step saves anything, so the shots run in parallel.

const web = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(web, "..");
const port = Number(process.env.KINDEV_PORT ?? "8080");
const baseURL = `http://127.0.0.1:${port}`;

export default defineConfig({
  testDir: "e2e/docs",
  testMatch: "**/*.shots.ts",
  outputDir: "test-results/docs",
  forbidOnly: !!process.env.CI,
  fullyParallel: true,
  retries: 0,
  workers: process.env.CI ? 3 : 2,
  timeout: 60_000,
  reporter: [["list"]],
  globalSetup: "./e2e/support/global-setup.ts",
  expect: { timeout: 10_000 },
  use: { baseURL },
  webServer: {
    // A demo directory only: --reset refuses to remove anything the demo seed did not create.
    command: `"${path.join(repo, "bin", "ai-platform")}" demo --reset --now ${DEMO_NOW} --addr 127.0.0.1:${port} --data-dir "${path.join(repo, "data", "docs-shots")}"`,
    url: `${baseURL}/api/health`,
    reuseExistingServer: false,
    timeout: 180_000,
    stdout: "ignore",
    stderr: "pipe",
    gracefulShutdown: { signal: "SIGTERM", timeout: 10_000 },
  },
});
