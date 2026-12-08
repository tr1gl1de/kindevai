import { defineConfig } from "@playwright/test";
import path from "node:path";
import { fileURLToPath } from "node:url";

// KIN-183/KIN-184: the investor demo path end to end — sign in, overview, create a task, Plan with AI, the run to the
// merge, the artifact download, an approval. Its own fresh `make demo` seed (wall clock, as an investor sees it) on
// http://localhost:<port> (the address the demo prints; passkeys need it), apart from the visual suite, whose
// screenshots must not see the tasks this run creates. `make test-demo-flow` runs it after building the binary.

const web = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(web, "..");
const port = Number(process.env.KINDEV_PORT ?? "8080");
const baseURL = `http://localhost:${port}`;
const ci = !!process.env.CI;

export default defineConfig({
  testDir: "e2e",
  testMatch: "**/*.flow.ts",
  outputDir: "test-results/demo-flow",
  forbidOnly: ci,
  retries: 0,
  workers: 1,
  timeout: 180_000,
  reporter: ci ? [["list"], ["html", { open: "never", outputFolder: "playwright-report/demo-flow" }]] : [["list"]],
  expect: { timeout: 15_000 },
  use: { baseURL, timezoneId: "UTC", locale: "en-US", viewport: { width: 1440, height: 900 }, trace: "retain-on-failure" },
  webServer: {
    // A demo directory only: --reset refuses to remove anything the demo seed did not create.
    command: `"${path.join(repo, "bin", "ai-platform")}" demo --reset --addr 127.0.0.1:${port} --data-dir "${path.join(repo, "data", "demo-flow")}"`,
    url: `${baseURL}/api/health`,
    reuseExistingServer: false,
    timeout: 180_000,
    stdout: "pipe",
    stderr: "pipe",
    gracefulShutdown: { signal: "SIGTERM", timeout: 10_000 },
  },
});
