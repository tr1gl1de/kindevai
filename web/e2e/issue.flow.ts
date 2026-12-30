import { expect, test, type Page } from "@playwright/test";
import { DEMO_PASSWORD } from "./support/demo";
import { signIn } from "./support/flow";
import { confirmStepUps } from "./support/stepUp";

// KIN-246: the card page clicked through on a fresh `make demo` seed (playwright.demo.config.ts): open a card from the
// board, edit it with a preview, survive someone else's edit without losing the text, comment, link (a cycle is
// refused with the reason), attach a file, run the agent and follow its task, force a blocked card, reach the previous
// run and delete a card. What was saved is checked again after a reload.
test.describe.configure({ mode: "serial" });
test.use({ actionTimeout: 15_000 });

const region = (page: Page, name: string) => page.getByRole("region", { name, exact: true });

// KIN-344: two short lists share a line on a phone; the repository has long names and a hint, so it takes the whole line.
test("on a phone the repository to start in is as wide as the card's other full-width fields", async ({ page }) => {
  await confirmStepUps(page, DEMO_PASSWORD); // KIN-442: the panel asks for a step-up before guarded actions
  await page.setViewportSize({ width: 390, height: 844 });
  await signIn(page);
  await page.goto("/issues/PAY-5");
  const details = region(page, "Details");
  const width = async (label: string) => Math.round((await details.getByLabel(label).boundingBox())!.width);
  await expect(details.getByLabel("Start in repository")).toBeVisible();
  expect(await width("Start in repository")).toBe(await width("Estimate"));
  expect(await width("Priority")).toBeLessThan(await width("Estimate"));
  expect(await details.getByText("The agent reads acme-payments/payments-api when it plans. The plan may still change the others.").evaluate((e) => e.getBoundingClientRect().width)).toBeGreaterThan(await width("Priority"));
});

test("a card is opened from the board, edited, discussed, linked and given a file", async ({ page }) => {
  await confirmStepUps(page, DEMO_PASSWORD); // KIN-442: the panel asks for a step-up before guarded actions
  await signIn(page);
  await page.getByRole("link", { name: "Board", exact: true }).click();
  await page.getByRole("link", { name: "Show refund status on the order page" }).click();
  await expect(page).toHaveURL(/\/issues\/PAY-5$/);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(/PAY-5 Show refund status/);

  // Edit with a preview; a teammate saves another description meanwhile.
  await page.getByRole("button", { name: "Edit title and description" }).click();
  await page.getByRole("textbox", { name: "Description" }).fill("Show **every** refund state");
  await page.getByText("Preview", { exact: true }).click();
  await expect(region(page, "Preview").locator("strong")).toHaveText("every");
  const status = await page.evaluate(async () => {
    const card = (await (await fetch("/api/issues/PAY-5")).json()) as { version: number };
    const res = await fetch("/api/issues/PAY-5", {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ version: card.version, description: "A teammate's text" }),
    });
    return res.status;
  });
  expect(status).toBe(200);
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByRole("alert").filter({ hasText: "Someone changed this text" })).toBeVisible();
  await expect(page.getByRole("textbox", { name: "Their description" })).toHaveValue("A teammate's text");
  await page.getByRole("button", { name: "Save my text" }).click();
  await expect(region(page, "Description").locator("strong")).toHaveText("every");

  // Fields.
  const details = region(page, "Details");
  await details.getByLabel("Priority").selectOption("high");
  await details.getByLabel("Estimate").fill("1d 2h");
  await details.getByRole("button", { name: "Save" }).click();
  await expect(details.getByLabel("Estimate")).toHaveValue("10h");
  await details.getByRole("button", { name: "Edit labels" }).click();
  await details.getByLabel("New label").fill("support");
  await details.getByRole("button", { name: "Add label" }).click();
  await expect(details.getByRole("checkbox", { name: "support" })).toBeChecked();
  await details.getByRole("button", { name: "Save" }).click();
  await expect(details.getByRole("listitem").filter({ hasText: "support" })).toBeVisible();

  // Comment, links, file.
  await page.getByLabel("Add a comment").fill("Ready for the agent");
  await page.getByRole("button", { name: "Comment", exact: true }).click();
  await expect(page.getByRole("listitem", { name: "Comment by demo" })).toContainText("Ready for the agent");
  const links = region(page, "Links");
  await links.getByLabel("This card").selectOption("blocks");
  await links.getByLabel("Other card").fill("PAY-2");
  await links.getByRole("button", { name: "Add link" }).click();
  await expect(links.getByRole("list", { name: "Blocks", exact: true }).getByRole("link", { name: /^PAY-2 / })).toBeVisible();
  await links.getByLabel("This card").selectOption("blocked_by");
  await links.getByLabel("Other card").fill("2");
  await links.getByRole("button", { name: "Add link" }).click();
  await expect(links.getByText("PAY-2 and PAY-5 would wait for each other")).toBeVisible();
  await page.getByLabel("Attach files").setInputFiles({ name: "refund-states.txt", mimeType: "text/plain", buffer: Buffer.from("requested\napproved\n") });
  await expect(page.getByRole("link", { name: "refund-states.txt" })).toBeVisible();

  await page.reload();
  await expect(region(page, "Description").locator("strong")).toHaveText("every");
  await expect(details.getByLabel("Priority")).toHaveValue("high");
  await expect(page.getByRole("link", { name: "refund-states.txt" })).toBeVisible();
  await expect(region(page, "History").getByText("Added a link: Blocks PAY-2")).toBeVisible();
});

test("the agent runs from a card, a blocked card needs the Owner's word, earlier runs stay reachable", async ({ page }) => {
  await confirmStepUps(page, DEMO_PASSWORD); // KIN-442: the panel asks for a step-up before guarded actions
  await signIn(page);
  await page.goto("/issues/PAY-5");
  const agent = region(page, "Agent");
  await expect(agent.getByRole("heading", { name: "Previous runs" })).toBeVisible();
  await agent.getByRole("button", { name: "Run again" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Run again" }).click();
  await agent.getByRole("link", { name: "Open agent task", exact: true }).first().click();
  await expect(page).toHaveURL(/\/tasks\//);
  // The task leads back to its card, where the state moves on without a reload until the demo run is merged.
  await page.getByRole("link", { name: "PAY-5", exact: true }).click();
  await expect(agent.getByRole("status")).toContainText("Done", { timeout: 120_000 });
  await expect(region(page, "Details").getByText("Done", { exact: true })).toBeVisible();
  await agent.getByRole("link", { name: /^Open agent task .+\d{4}/ }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Show refund status on the order page" })).toBeVisible();

  await page.goto("/issues/PAY-4");
  await expect(agent.getByRole("button", { name: "Run with agent" })).toBeDisabled();
  await expect(agent.getByRole("link", { name: /^PAY-9 / })).toBeVisible();
  await agent.getByRole("button", { name: "Run anyway" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Run anyway" }).click();
  await expect(agent.getByRole("link", { name: "Open agent task", exact: true })).toBeVisible();
  await expect(region(page, "History").getByText("Started the agent despite open blocking cards")).toBeVisible();

  await page.goto("/issues/PAY-1");
  await page.getByRole("button", { name: "More actions for PAY-1" }).click();
  await page.getByRole("menuitem", { name: "Delete card" }).click();
  await page.getByRole("alertdialog", { name: "Delete PAY-1?" }).getByRole("button", { name: "Delete card" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Acme Payments board" })).toBeVisible();
  await expect(page.getByRole("link", { name: "Support instant SEPA payouts" })).toHaveCount(0);
});
