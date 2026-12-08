import { expect, test } from "@playwright/test";
import { DEMO_LOGIN, DEMO_PASSWORD } from "./support/demo";

// KIN-183/KIN-184: the investor demo path, as a presenter clicks it on `make demo` (playwright.demo.config.ts).

test("the investor demo runs from sign-in to a merged change with a downloadable artifact", async ({ page }) => {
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
  const integrations = page.getByRole("region", { name: "Integrations" });
  await expect(integrations.getByRole("list", { name: "Integration status" })).toContainText("Demo");
  await expect(page.getByText(/Finish setup|Not set up/)).toHaveCount(0);

  // Register a passkey in Security (the virtual authenticator answers); signing in with it closes the run below.
  await page.goto("/account/security");
  await page.getByRole("button", { name: "Add a passkey" }).click();
  const add = page.getByRole("dialog").or(page.getByRole("alertdialog"));
  await add.getByLabel("Passkey name").fill("Presenter laptop");
  await add.getByRole("button", { name: "Create passkey" }).click();
  await expect(page.getByText("Passkey “Presenter laptop” added. You can sign in with it now.")).toBeVisible();

  // Create a task: it opens.
  const title = "Show a receipt link after payment";
  await page.goto("/tasks");
  await page.getByRole("button", { name: "Create task" }).first().click();
  await page.getByLabel("Title").fill(title);
  await page.getByRole("button", { name: "Create task" }).last().click();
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
  await page.getByRole("link", { name: "Backfill job for the Q3 ledger" }).first().click();
  await page.getByRole("button", { name: /^Approve revision/ }).click();
  await expect(page.getByText("Approved.")).toBeVisible();
  await page.goto("/tasks");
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
  await expect(overview.or(passkey)).toBeVisible();
  if (await passkey.isVisible()) await passkey.click();
  await expect(overview).toBeVisible();
  await page.goto("/account/security");
  await expect(page.getByText(/last used/)).toBeVisible();
});
