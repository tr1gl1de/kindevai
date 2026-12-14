import { defineConfig } from "@playwright/test";
import path from "node:path";
import { fileURLToPath } from "node:url";

// KIN-373: the IDE concept (e2e/concept): its accessibility checks, the pictures for the owner and the walk that counts clicks in
// today's app and in both variants. Today's app is the demo on its own fresh seed. `make concept-check`; not a part of CI.
const repo = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const baseURL = `http://127.0.0.1:${process.env.KINDEV_PORT ?? "8080"}`;

export default defineConfig({
  testDir: "e2e/concept",
  testMatch: "**/*.concept.ts",
  outputDir: "test-results/concept",
  fullyParallel: true,
  retries: 0,
  workers: 2,
  timeout: 60_000,
  reporter: [["list"]],
  expect: { timeout: 10_000 },
  use: { baseURL, locale: "ru", contextOptions: { reducedMotion: "reduce" } },
  webServer: {
    command: `"${path.join(repo, "bin", "ai-platform")}" demo --reset --addr ${new URL(baseURL).host} --data-dir "${path.join(repo, "data", "concept")}"`,
    url: `${baseURL}/api/health`,
    reuseExistingServer: false,
    timeout: 180_000,
    stdout: "ignore",
    stderr: "pipe",
    gracefulShutdown: { signal: "SIGTERM", timeout: 10_000 },
  },
});
