import { expect } from "@playwright/test";
import { ids, prepare, settle, test } from "./support/page";
import { screens } from "./support/screens";
import type { Variant } from "./support/matrix";

// KIN-564: the default (workbench) shell's task desk shows the steps with their attempts and the agent's thinking, on a
// computer (a tab) and on a phone / in the Mini App (a folded section, open on ?tab=steps). Takes no pictures.
test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });

const screen = (name: string) => screens.find((s) => s.name === name)!;

async function open(page: Parameters<typeof prepare>[0], v: Variant, name: string) {
  const s = screen(name);
  await prepare(page, v, s);
  await page.goto(s.path(ids()));
  await settle(page);
  expect(page.url()).not.toContain("shell=classic");
  return s;
}

test("task-steps: the attempts are on the default shell", async ({ page }, info) => {
  await open(page, info.project.metadata as Variant, "task-steps");
  await expect(page.locator(".attempt-list").first()).toBeVisible();
  await page.locator(".attempt-list summary").first().click();
  await expect(page.locator(".attempt-body .attempt-workspace, .attempt-body .attempt-log").first()).toBeVisible();
});

test("task-thinking: a running agent's thinking is on the default shell", async ({ page }, info) => {
  const s = await open(page, info.project.metadata as Variant, "task-thinking");
  await s.open!(page);
  await expect(page.locator(".thinking-text")).toBeVisible();
});
