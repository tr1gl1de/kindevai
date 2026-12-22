import { expect, test, type Page } from "@playwright/test";
import { DEMO_LOGIN, DEMO_PASSWORD } from "./support/demo";
import { confirmStepUps } from "./support/stepUp";
import { notice } from "./support/flow";

// KIN-183/KIN-184: the investor demo path, as a presenter clicks it on `make demo` (playwright.demo.config.ts).
// In order, one after the other: the last test checks what the whole run left behind (KIN-195).
test.describe.configure({ mode: "serial" });

/** Approves the open request. A press in the first moments after the button appears is ignored on purpose (KIN-277). */
async function approve(page: Page) {
  const button = page.getByRole("button", { name: /^Approve revision/ });
  await expect(button).toBeVisible();
  await page.waitForTimeout(700);
  await button.click();
  await expect(notice(page, "Approved.")).toBeVisible();
}

test("the investor demo runs from sign-in to a merged change with a downloadable artifact", async ({ page }) => {
  await confirmStepUps(page, DEMO_PASSWORD); // KIN-442: the panel asks for a step-up before guarded actions
  // A virtual platform authenticator stands in for the presenter's (Chromium DevTools WebAuthn domain).
  const cdp = await page.context().newCDPSession(page);
  await cdp.send("WebAuthn.enable");
  await cdp.send("WebAuthn.addVirtualAuthenticator", { options: { protocol: "ctap2", transport: "internal",
    hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true } });

  // Sign in at the printed localhost address: passkey sign-in is offered there, then the password.
  await page.goto("/");
  await expect(page.getByRole("button", { name: "Sign in with a passkey" })).toBeVisible();
  await page.getByRole("button", { name: "Use login and password" }).click();
  await page.getByLabel("Login").fill(DEMO_LOGIN);
  await page.getByLabel("Password").fill(DEMO_PASSWORD);
  await page.getByRole("button", { name: "Sign in", exact: true }).click();

  // The overview looks set up: no setup checklist, no "Not set up" integration.
  await expect(page.getByRole("heading", { level: 1, name: "Overview" })).toBeVisible();
  await page.getByText("Statistics and activity").click(); // KIN-486: healthy integrations stand in this fold
  const integrations = page.getByRole("region", { name: "Integrations" });
  await expect(integrations.getByRole("list", { name: "Integration status" })).toContainText("Demo");
  await expect(page.getByText(/Finish setup|Not set up/)).toHaveCount(0);

  // Register a passkey in Security (the virtual authenticator answers); signing in with it closes the run below.
  await page.goto("/account/security");
  await page.getByRole("button", { name: "Add a passkey" }).click();
  const add = page.getByRole("dialog").or(page.getByRole("alertdialog"));
  await add.getByLabel("Passkey name").fill("Presenter laptop");
  await add.getByRole("button", { name: "Create passkey" }).click();
  await expect(notice(page, "Passkey “Presenter laptop” added. You can sign in with it now.")).toBeVisible();

  // Create a task: it opens.
  const title = "Show a receipt link after payment";
  await page.goto("/tasks");
  await page.getByRole("button", { name: "New task" }).click();
  await page.getByLabel("Title").fill(title);
  await page.getByRole("button", { name: "Create task" }).click();
  await expect(page.getByRole("heading", { level: 1, name: title })).toBeVisible();

  // Plan with AI: the demo plans, implements, reviews, opens the pull request and merges, with no other click.
  const header = page.getByRole("heading", { level: 1, name: title }).locator("xpath=ancestor::header[1]");
  await header.getByRole("button", { name: "Plan with AI" }).click();
  const confirm = page.getByRole("alertdialog");
  if (await confirm.isVisible().catch(() => false)) await confirm.getByRole("button", { name: "Plan with AI" }).click();
  await expect(header.getByText("Completed", { exact: true })).toBeVisible({ timeout: 90_000 });
  await expect(header.getByText("Merged", { exact: true })).toBeVisible();
  await expect(page.locator("body")).not.toContainText(/mock|no AI/i);

  // The run's report is in the Files panel, captioned by its step, and downloads.
  const files = page.getByRole("region", { name: "Files" });
  await expect(files.getByRole("heading", { name: `${title} · attempt 1` })).toBeVisible();
  const download = page.waitForEvent("download");
  await files.getByRole("link", { name: "Download demo-report.md" }).click();
  expect((await download).suggestedFilename()).toBe("demo-report.md");

  // Approve a merge waiting in the Approval Center: the in-process GitHub merges it.
  await page.goto("/approvals");
  await page.getByRole("link", { name: "Review and decide (Merge into dev: Backfill job for the Q3 ledger)" }).click();
  await approve(page);
  await page.goto("/tasks?state=all");
  await page.getByRole("link", { name: "Backfill job for the Q3 ledger" }).first().click();
  await expect(page.getByRole("heading", { level: 1, name: "Backfill job for the Q3 ledger" }).locator("xpath=ancestor::header[1]")
    .getByText("Completed", { exact: true })).toBeVisible({ timeout: 60_000 });

  // Signed out, the presenter signs back in with the passkey: from the login field's autofill (the virtual
  // authenticator answers it at once) or the "Sign in with a passkey" button.
  await page.context().clearCookies();
  expect(await page.context().cookies()).toEqual([]);
  await page.goto("/");
  const overview = page.getByRole("heading", { level: 1, name: "Overview" });
  const passkey = page.getByRole("button", { name: "Sign in with a passkey" });
  // The autofill may sign in at any moment, also between seeing the button and clicking it (the button is then
  // gone and a plain click waits for it until the test times out, KIN-193): click it only while it is there.
  await expect(async () => {
    if (await passkey.isVisible()) await passkey.click({ timeout: 1_000 }).catch(() => {});
    await expect(overview).toBeVisible({ timeout: 2_000 });
  }).toPass({ timeout: 30_000 });
  await page.goto("/account/security");
  await expect(page.getByText(/last used/)).toBeVisible();
});

// KIN-191: approving a seeded plan in the Approval Center plays it in the demo: the run, the pull request's CI, then
// the merge approval the L2 policy asks for, to a merged change. No dead end at Ready.
test("an approved seeded plan runs to a merged change", async ({ page }) => {
  await confirmStepUps(page, DEMO_PASSWORD); // KIN-442: the panel asks for a step-up before guarded actions
  const title = "Drop the legacy CSV exporter";
  await page.goto("/");
  await page.getByRole("button", { name: "Use login and password" }).click();
  await page.getByLabel("Login").fill(DEMO_LOGIN);
  await page.getByLabel("Password").fill(DEMO_PASSWORD);
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Overview" })).toBeVisible();

  // Approve the plan, then the merge once the run reached it (the merge approval waits for the verified change).
  for (const request of ["Run the plan", "Merge into dev"]) {
    await expect(async () => {
      await page.goto("/approvals");
      await page.getByRole("link", { name: `Review and decide (${request}: ${title})` }).click();
      await expect(page.getByRole("button", { name: /^Approve revision/ })).toBeVisible({ timeout: 2_000 });
    }).toPass({ timeout: 90_000 });
    await approve(page);
  }
  await page.goto("/tasks?state=all");
  await page.getByRole("link", { name: title }).first().click();
  const header = page.getByRole("heading", { level: 1, name: title }).locator("xpath=ancestor::header[1]");
  await expect(header.getByText("Completed", { exact: true })).toBeVisible({ timeout: 90_000 });
  await expect(header.getByText("Merged", { exact: true })).toBeVisible();
});

// KIN-195: the demo's integrations are demo fakes: the write-backs the run sends to YouTrack (a seeded task linked to an
// issue completes) succeed without a call, so nothing goes dead and no write-back alert is raised.
test("the demo run leaves no dead outbox message and no write-back alert", async ({ page }) => {
  await confirmStepUps(page, DEMO_PASSWORD); // KIN-442: the panel asks for a step-up before guarded actions
  await page.goto("/");
  await page.getByRole("button", { name: "Use login and password" }).click();
  await page.getByLabel("Login").fill(DEMO_LOGIN);
  await page.getByLabel("Password").fill(DEMO_PASSWORD);
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Overview" })).toBeVisible();

  const dead = await page.request.get("/api/messaging/outbox/dead?limit=200");
  expect(dead.ok()).toBe(true);
  expect((await dead.json() as { topic: string; lastError: string }[]).map((m) => `${m.topic}: ${m.lastError}`)).toEqual([]);
  const alerts = await page.request.get("/api/alerts?state=all");
  expect(alerts.ok()).toBe(true);
  const kinds = (await alerts.json() as { kind: string }[]).map((a) => a.kind);
  expect(kinds.filter((k) => k === "youtrack_write_failed")).toEqual([]);
});
