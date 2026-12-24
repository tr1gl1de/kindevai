import { expect, test, type Page } from "@playwright/test";
import { execFile, spawn, type ChildProcess } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { notice } from "./support/flow";
import { DEMO_LOGIN, DEMO_PASSWORD } from "./support/demo";
import { confirmStepUps, fetchConfirmed } from "./support/stepUp";

// KIN-266: "Add machine" on a real server (playwright.demo.config.ts) with the real ai-runner binary: the command with
// this panel's address, the token copied from the dialog, the machine appearing, its approval, and online. The runner is
// revoked at the end, so it takes no work from the other flows.
test.use({ actionTimeout: 15_000, permissions: ["clipboard-read", "clipboard-write"] });

const repo = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..", "..");
const agent = path.join(repo, "bin", "ai-runner");
let dir = "";
let daemon: ChildProcess | undefined;

test.beforeEach(() => {
  dir = mkdtempSync(path.join(tmpdir(), "kindevai-add-runner-"));
});
test.afterEach(async () => {
  if (daemon && daemon.exitCode === null) {
    const gone = new Promise((r) => daemon!.once("exit", r));
    daemon.kill("SIGTERM");
    await gone;
  }
  rmSync(dir, { recursive: true, force: true });
});

async function signIn(page: Page) {
  await page.goto("/");
  await page.getByRole("button", { name: "Use login and password" }).click();
  await page.getByLabel("Login").fill(DEMO_LOGIN);
  await page.getByLabel("Password").fill(DEMO_PASSWORD);
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Overview" })).toBeVisible();
}

const clipboard = (page: Page) => page.evaluate(() => navigator.clipboard.readText());

test("add a runner: copy the command, paste the token, approve, online", async ({ page, baseURL }) => {
  await confirmStepUps(page, DEMO_PASSWORD); // KIN-442: the panel asks for a step-up before guarded actions
  await signIn(page);
  await page.goto("/machines");
  await page.getByRole("button", { name: "Add machine" }).click();
  const dialog = page.getByRole("dialog", { name: "Add machine" });

  await dialog.getByRole("button", { name: "Copy command" }).click();
  await expect(notice(page, "Copied to the clipboard.")).toBeVisible();
  const command = await clipboard(page);
  expect(command).toContain(`install.sh | sh -s -- runner --server ${baseURL}`);
  await dialog.getByRole("button", { name: "Copy token" }).click();
  await expect.poll(() => clipboard(page)).not.toBe(command);
  const token = await clipboard(page);
  expect(command).not.toContain(token);

  // A phone: nothing wider than the screen, also with the options open.
  await page.setViewportSize({ width: 320, height: 640 });
  await dialog.getByText("Other system or options").click();
  await dialog.getByText("System service (sudo)").click();
  await expect(dialog.getByText(/\| sudo sh -s -- runner/)).toBeVisible();
  expect(await dialog.evaluate((d) => d.scrollWidth - d.clientWidth)).toBeLessThanOrEqual(0);
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0);
  await page.setViewportSize({ width: 1440, height: 900 });

  // What install.sh runs on the machine.
  const tokenFile = path.join(dir, "token");
  writeFileSync(tokenFile, token, { mode: 0o600 });
  const data = path.join(dir, "data");
  await promisify(execFile)(agent, ["enroll", "--server", baseURL!, "--data-dir", data, "--token-file", tokenFile]);
  await expect(dialog.getByText(/is registered\. Approve it/)).toBeVisible();
  const { stdout } = await promisify(execFile)(agent, ["fingerprint", "--data-dir", data]);
  await expect(dialog.locator(".fingerprint")).toHaveText(/SHA256:\S+/.exec(stdout)![0]);

  await dialog.getByRole("checkbox").first().check();
  await dialog.getByRole("button", { name: "Approve machine" }).click();
  await expect(dialog.getByText(/is approved\. Waiting/)).toBeVisible();
  // It accepts no project's work and sees no AI CLI or login of the machine the test runs on.
  daemon = spawn(agent, ["run", "--data-dir", data, "--projects", "none"], { stdio: "ignore", env: { HOME: dir, PATH: "/usr/bin:/bin" } });
  await expect(dialog.getByText(/is online/)).toBeVisible({ timeout: 60_000 });
  // KIN-290: the next step is an AI CLI: the runner has none here, and nothing is installed by itself.
  const clis = dialog.getByRole("region", { name: "AI programs" });
  await expect(clis.getByText("Not installed")).toHaveCount(2, { timeout: 30_000 });
  await expect(clis.getByRole("button", { name: "Install Claude Code" })).toBeEnabled();

  // KIN-571: the public IPv4 check is optional (KIN-513), so adding a machine asks nothing about it.
  await expect(dialog.getByRole("heading", { name: "Public IPv4 for AI programs" })).toHaveCount(0);

  // KIN-275: its page says what is left, the AI CLI alone, and offers the check without requiring it.
  await dialog.getByRole("link", { name: "Open machine" }).click();
  const left = page.getByRole("region", { name: /gets no tasks yet: 1 step left/ });
  await expect(left).toBeVisible();
  await expect(left.getByText(/IPv4/)).toHaveCount(0);
  await page.getByRole("tab", { name: "Access" }).click();
  const check = page.getByRole("region", { name: "Public IPv4 for AI programs" });
  await expect(check.getByText("Off", { exact: true })).toBeVisible();
  await expect(check.getByRole("button", { name: /^Turn on for / })).toBeVisible();
  const id = new URL(page.url()).pathname.split("/").at(-1)!;
  const revoked = await fetchConfirmed(page.request, new URL(page.url()).origin, `/api/runners/${id}/revoke`, { method: "POST" }, DEMO_PASSWORD);
  expect(revoked.ok()).toBe(true);
});
