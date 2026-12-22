import { expect, test, type Page } from "@playwright/test";
import { DEMO_PASSWORD } from "./support/demo";
import { notice, signIn } from "./support/flow";
import { confirmStepUps } from "./support/stepUp";

// KIN-248: the Tracker tab on a real server (playwright.demo.config.ts): a new project starts on the built-in board;
// its columns are added, reordered and deleted; the source of tasks is switched and switched back; a project with
// active agent tasks shows them and is not switched. The last flow file, so its project disturbs no other.
test.use({ actionTimeout: 15_000 });

interface Tracker {
  provider: string;
  key: string;
  columns: { name: string; category: string; wipLimit?: number }[];
}

async function tracker(page: Page, projectId: string): Promise<Tracker> {
  const res = await page.request.get(`/api/projects/${projectId}/tracker`);
  expect(res.ok()).toBe(true);
  return (await res.json()) as Tracker;
}

test("a project's tracker: default board, columns, switching the source of tasks", async ({ page }) => {
  await confirmStepUps(page, DEMO_PASSWORD); // KIN-442: the panel asks for a step-up before guarded actions
  await signIn(page);
  const created = await page.request.post("/api/projects", {
    data: { name: "Tracker flow", slug: "tracker-flow" },
    headers: { Origin: new URL(page.url()).origin },
  });
  expect(created.status()).toBe(201);
  const { id } = (await created.json()) as { id: string };

  await page.goto(`/projects/${id}`);
  await page.getByRole("tab", { name: "Tracker" }).click();
  await expect(page.getByRole("region", { name: "Built-in board" }).getByText("In use")).toBeVisible();
  await page.getByRole("heading", { name: "Board settings" }).click(); // folded (KIN-589)
  const row = (name: string) => page.getByRole("listitem", { name: new RegExp(`^Column \\d+: ${name}$`) });
  await expect(page.getByRole("listitem", { name: /^Column \d+:/ })).toHaveCount(6);

  // Keyboard only: focus stays on the moved column's button.
  await row("Review").getByRole("button", { name: "Move Review up" }).focus();
  await page.keyboard.press("Enter");
  await expect(row("Review").getByRole("button", { name: "Move Review up" })).toBeFocused();
  await row("Backlog").getByRole("button", { name: "Delete Backlog" }).click();
  await page.getByRole("button", { name: "Add column" }).click();
  await page.keyboard.type("QA");
  await row("QA").getByLabel("Category").selectOption("review");
  await row("QA").getByLabel("WIP limit").fill("2");
  await expect(page.getByRole("button", { name: "Switch to YouTrack" })).toBeDisabled();
  await page.getByRole("button", { name: "Save board settings" }).click();
  await expect(notice(page, "Board settings saved.")).toBeVisible();
  const saved = await tracker(page, id);
  expect(saved.columns.map((c) => c.name)).toEqual(["To do", "Review", "In progress", "Blocked", "Done", "QA"]);
  expect(saved.columns.at(-1)).toMatchObject({ category: "review", wipLimit: 2 });

  const added = await page.request.post(`/api/projects/${id}/issues`, { data: { title: "Read me later" }, headers: { Origin: new URL(page.url()).origin } });
  expect(added.status()).toBe(201);
  await page.getByRole("button", { name: "Switch to YouTrack" }).click();
  const dialog = page.getByRole("alertdialog", { name: "Switch to YouTrack?" });
  await expect(dialog).toContainText("No data is transferred");
  await dialog.getByRole("button", { name: "Switch to YouTrack" }).click();
  await expect(page.getByRole("region", { name: "YouTrack", exact: true }).getByText("In use")).toBeVisible();
  expect((await tracker(page, id)).provider).toBe("youtrack");

  // KIN-261: the board and its cards are a read-only archive now, for the server too.
  await expect(page.getByRole("button", { name: "Save board settings" })).toHaveCount(0);
  const refused = await page.request.post(`/api/projects/${id}/issues`, { data: { title: "Late" }, headers: { Origin: new URL(page.url()).origin } });
  expect(refused.status()).toBe(409);
  expect(((await refused.json()) as { error: string }).error).toBe("not_local_tracker");
  // KIN-380: the board is YouTrack's now, and says so while the project is not linked; the old cards are one step away.
  await page.goto(`/projects/${id}/board`);
  await expect(page.getByRole("region", { name: "The project is not linked to YouTrack" })).toBeVisible();
  await page.getByRole("link", { name: "Cards of the former built-in board" }).click();
  await expect(page.getByRole("region", { name: "This board is read-only" })).toBeVisible();
  await page.getByRole("link", { name: "Read me later" }).click();
  await expect(page.getByRole("region", { name: "This card is read-only" })).toBeVisible();
  await expect(page.getByRole("main").getByRole("button")).toHaveCount(0);
  await page.getByRole("link", { name: "Tracker settings" }).click();
  await page.getByRole("button", { name: "Switch to the built-in board" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Switch to the built-in board" }).click();
  await expect(page.getByRole("region", { name: "Built-in board" }).getByText("In use")).toBeVisible();
  expect((await tracker(page, id)).provider).toBe("local");
});

test("active agent tasks prevent the switch and are listed", async ({ page }) => {
  await confirmStepUps(page, DEMO_PASSWORD); // KIN-442: the panel asks for a step-up before guarded actions
  await signIn(page);
  const projects = (await (await page.request.get("/api/projects")).json()) as { id: string; name: string }[];
  const acme = projects.find((p) => p.name === "Acme Payments");
  if (!acme) throw new Error("demo dataset: no project Acme Payments");
  const before = (await tracker(page, acme.id)).provider;
  await page.goto(`/projects/${acme.id}/tracker`);
  await page.getByRole("button", { name: /^Switch to / }).click();
  const blocked = page.getByRole("region", { name: /active tasks? prevents? the switch/ });
  await expect(blocked).toBeVisible();
  await expect(blocked.getByRole("link").first()).toHaveAttribute("href", /^\/tasks\//);
  await expect(page.getByRole("alertdialog")).toHaveCount(0);
  expect((await tracker(page, acme.id)).provider).toBe(before);
});
