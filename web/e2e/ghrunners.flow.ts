import { expect, test, type BrowserContext, type Page } from "@playwright/test";
import { DEMO_LOGIN, DEMO_PASSWORD } from "./support/demo";
import { notice } from "./support/flow";

// KIN-221: the GitHub runner screens of epic KIN-206 clicked through on a fresh `make demo` seed
// (playwright.demo.config.ts): the deploy form (main path, the oversubscription confirmation, the Docker mode risks,
// the host-socket opt-in with its step-up), the server's policy and schedule editor, and the list's bulk actions.
// In order: the bulk test removes what the deploy tests created.
test.describe.configure({ mode: "serial" });
test.use({ actionTimeout: 15_000 });

const SERVER = "build-01";
const REPO = "acme-payments/checkout-web";

// One sign-in for the file, shared through the storage state: sign-in is rate limited, and the investor demo flow
// that runs after this file signs in again.
let session: Awaited<ReturnType<BrowserContext["storageState"]>> | undefined;

test.beforeAll(async ({ browser }) => {
  const ctx = await browser.newContext();
  const page = await ctx.newPage();
  await page.goto("/");
  await page.getByRole("button", { name: "Use login and password" }).click();
  await page.getByLabel("Login").fill(DEMO_LOGIN);
  await page.getByLabel("Password").fill(DEMO_PASSWORD);
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Overview" })).toBeVisible();
  session = await ctx.storageState();
  await ctx.close();
});

async function signIn(page: Page) {
  await page.context().addCookies(session!.cookies);
}

interface ApiRunner {
  id: string;
  name: string;
  nodeId: string;
  repository: string;
  manualOff?: boolean;
  desired: string;
  dockerMode?: string;
}

async function ghRunners(page: Page): Promise<ApiRunner[]> {
  const res = await page.request.get("/api/ghrunners");
  expect(res.ok()).toBe(true);
  const body = (await res.json()) as ApiRunner[] | { runners: ApiRunner[] };
  return Array.isArray(body) ? body : body.runners;
}

async function serverId(page: Page, host = SERVER): Promise<string> {
  const res = await page.request.get("/api/runners");
  expect(res.ok()).toBe(true);
  const hit = ((await res.json()) as { id: string; hostname: string }[]).find((r) => r.hostname === host);
  if (!hit) throw new Error(`demo dataset: no server ${host}`);
  return hit.id;
}

const chooseRepo = async (page: Page, repo: string) => {
  await page.getByRole("combobox", { name: "Repository" }).click();
  await page.getByRole("option", { name: repo }).click();
};

/** Opens the form and chooses build-01 and the repository. */
async function toForm(page: Page, repo = REPO) {
  await page.goto("/github-runners/new");
  await expect(page.getByRole("heading", { level: 1, name: "Deploy GitHub runners" })).toBeVisible();
  await page.getByRole("combobox", { name: "Machine" }).selectOption({ label: SERVER });
  await chooseRepo(page, repo);
}

/** The form's sliders (ui/Slider, KIN-409): the range by its exact name, set like a drag would. */
async function fillRunners(page: Page, count: string, cpu: string, memory: string) {
  await page.getByRole("slider", { name: "Number of runners", exact: true }).fill(count);
  await page.getByRole("slider", { name: "CPU per runner", exact: true }).fill(cpu);
  await page.getByRole("slider", { name: "Memory per runner", exact: true }).fill(memory);
}

/** Confirms the step-up with the password; wrongFirst tries a wrong one first (once in the file: it counts against
 * the sign-in rate limit). */
async function confirmStepUp(page: Page, wrongFirst = false) {
  const dialog = page.getByRole("alertdialog", { name: "Confirm it’s you" });
  await expect(dialog).toBeVisible();
  if (wrongFirst) {
    await dialog.getByLabel("Your password").fill("not-the-password");
    await dialog.getByRole("button", { name: "Confirm with password" }).click();
    await expect(dialog.getByText(/^Wrong password/)).toBeVisible();
  }
  await dialog.getByLabel("Your password").fill(DEMO_PASSWORD);
  await dialog.getByRole("button", { name: "Confirm with password" }).click();
  await expect(dialog).toBeHidden();
}

test("the deploy form deploys a runner on a server from one page", async ({ page }) => {
  await signIn(page);
  const before = (await ghRunners(page)).length;
  await page.goto("/github-runners");
  await page.getByRole("link", { name: "Deploy runners" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Deploy GitHub runners" })).toBeVisible();

  // Nothing chosen: the start says what is missing.
  await page.getByRole("button", { name: "Deploy 1 runner" }).click();
  await expect(page.getByText("Choose a machine.")).toBeVisible();
  await expect(page.getByText("Choose a repository.")).toBeVisible();
  await page.getByRole("combobox", { name: "Machine" }).selectOption({ label: SERVER });
  await chooseRepo(page, REPO);

  // A value outside the server's range is never taken: typed into the exact field, it moves to the nearest allowed one.
  const exactCount = page.getByRole("spinbutton", { name: "Number of runners: exact value" });
  await exactCount.fill("0");
  await exactCount.press("Tab");
  await expect(exactCount).toHaveValue("1");
  await fillRunners(page, "1", "0.5", "1");

  // What will happen, then the start: the progress follows the new runner on the same page.
  const summary = page.getByRole("complementary", { name: "What will happen" });
  await expect(summary).toContainText("Docker starts 1 runner on build-01");
  await expect(summary).toContainText(REPO);
  await expect(page.getByText(/more than is free/)).toHaveCount(0);
  await page.getByRole("button", { name: "Deploy 1 runner" }).click();
  await expect(page.getByRole("heading", { level: 2, name: "Deployment" })).toBeFocused();
  await expect(page.getByText(/^0 of 1 runner ready/)).toBeVisible();
  const list = page.locator(".gh-progress-list");
  await expect(list.getByRole("link", { name: /^kdv-/ })).toBeVisible();
  await expect(list.getByRole("listitem").filter({ hasText: "Created" }).last()).toContainText("done");
  await expect(list.getByRole("listitem").filter({ hasText: "Registered on GitHub" }).last()).toContainText("waiting");

  await page.getByRole("link", { name: "Go to GitHub runners" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "GitHub runners" })).toBeVisible();
  expect((await ghRunners(page)).length).toBe(before + 1);
});

test("a plan beyond the server's CI capacity deploys only after the owner confirms it", async ({ page }) => {
  await signIn(page);
  const before = (await ghRunners(page)).length;
  await toForm(page);
  await fillRunners(page, "16", "2", "2");
  await expect(page.getByText(/more than is free/).first()).toBeVisible();

  // The server answers 409 oversubscribed: a confirmation, and cancel deploys nothing.
  await fillRunners(page, "2", "8", "2");
  await page.getByRole("button", { name: "Deploy 2 runners" }).click();
  const confirm = page.getByRole("alertdialog", { name: "Exceed the machine's CI capacity?" });
  await expect(confirm).toBeVisible();
  await confirm.getByRole("button", { name: "Cancel" }).click();
  await expect(confirm).toBeHidden();
  expect((await ghRunners(page)).length).toBe(before);

  await page.getByRole("button", { name: "Deploy 2 runners" }).click();
  await confirm.getByRole("button", { name: "Deploy anyway" }).click();
  await expect(page.getByRole("heading", { level: 2, name: "Deployment" })).toBeFocused();
  await expect(page.getByText(/^0 of 2 runners ready/)).toBeVisible();
  expect((await ghRunners(page)).length).toBe(before + 2);
});

test("the Docker modes state their risk; the server's Docker needs the trust opt-in and a step-up", async ({ page }) => {
  await signIn(page);
  const before = (await ghRunners(page)).length;
  await toForm(page);
  await fillRunners(page, "1", "0.5", "1");
  await page.getByText("Advanced settings").click();
  const modes = page.getByRole("radiogroup", { name: "Docker in jobs" });
  await expect(modes.getByText(/^Own Docker in a privileged sidecar/)).toBeVisible();
  await expect(modes.getByText(/^No Docker in jobs/)).toBeVisible();
  await expect(modes.getByText(/^Jobs use the machine's own Docker/)).toBeVisible();

  // No Docker: the review beside the form repeats its risk.
  const summary = page.getByRole("complementary", { name: "What will happen" });
  await modes.getByRole("radio", { name: /^No Docker/ }).check();
  await expect(summary.getByText(/^No Docker in jobs/)).toBeVisible();

  // The server's Docker: warnings, and the start refuses without the trust opt-in, also when the fold is shut.
  await modes.getByRole("radio", { name: /^Machine's Docker/ }).check();
  await expect(modes.getByText(/^Jobs get root on this machine/)).toBeVisible();
  await expect(modes.getByText("This machine hosts other applications: a job could stop or read them.")).toBeVisible();
  await expect(summary.getByText(/^Jobs use the machine's own Docker/)).toBeVisible();
  await page.getByText("Advanced settings").click();
  await page.getByRole("button", { name: "Deploy 1 runner" }).click();
  const trust = modes.getByRole("checkbox", { name: /I trust every workflow of this repository/ });
  await expect(modes.getByText("Confirm that you trust the repository, or choose another Docker mode.")).toBeVisible();
  await expect(trust).toBeFocused();
  await trust.check();

  // Deploy: the server's other applications are confirmed first, then one step-up (a wrong password is refused).
  await page.getByRole("button", { name: "Deploy 1 runner" }).click();
  const critical = page.getByRole("alertdialog", { name: "Deploy next to the machine's other applications?" });
  await expect(critical).toBeVisible();
  await critical.getByRole("button", { name: "Deploy with the machine's Docker" }).click();
  // When the earlier tests filled the server's CI capacity, that is confirmed before the step-up too.
  const over = page.getByRole("alertdialog", { name: "Exceed the machine's CI capacity?" });
  await expect(over.or(page.getByRole("alertdialog", { name: "Confirm it’s you" }))).toBeVisible();
  if (await over.isVisible()) await over.getByRole("button", { name: "Deploy anyway" }).click();
  await confirmStepUp(page, true);
  await expect(page.getByRole("heading", { level: 2, name: "Deployment" })).toBeFocused();
  const after = await ghRunners(page);
  expect(after.length).toBe(before + 1);
});

test("the policy page keeps own thresholds, returns the standard ones on request, then saves a schedule", async ({ page }) => {
  await signIn(page);
  const id = await serverId(page);
  type Policy = { suspend: Record<string, number>; disk: Record<string, number> } & Record<string, unknown>;
  const read = async () => (await (await page.request.get(`/api/runners/${id}/resource-policy`)).json()) as { policy: Policy; budget: { cpuMillis: number; memoryBytes: number } };
  const original = await read();
  // Thresholds set before (stricter ones ask for no step-up): the page has no field for them.
  const own = { ...original.policy, suspend: { ...original.policy.suspend, cpuAbovePercent: 70 } };
  await page.goto(`/machines/${id}/policy`);
  const put = await page.request.put(`/api/runners/${id}/resource-policy`, { data: { policy: own, budget: original.budget }, headers: { Origin: new URL(page.url()).origin } });
  expect(put.ok()).toBe(true);
  await page.reload();
  await expect(page.getByRole("heading", { level: 1, name: `Resource policy of ${SERVER}` })).toBeVisible();
  const form = page.getByRole("form", { name: "Resource policy" });
  await expect(form.getByText("Own thresholds saved: CPU above 70 %")).toBeVisible();

  // Saving a limit keeps them. The budget's scale ends at the machine (16 CPU).
  const budgetCpu = form.getByRole("region", { name: "CI budget" }).getByRole("slider", { name: "CPU", exact: true });
  await expect(budgetCpu).toHaveAttribute("max", "16");
  await budgetCpu.fill("12");
  await form.getByRole("button", { name: "Save changes" }).click();
  await expect(notice(page, "Saved. The machine applies it within seconds.")).toBeVisible();
  expect((await read()).policy.suspend.cpuAbovePercent).toBe(70);
  expect((await read()).budget.cpuMillis).toBe(12_000);

  // Back to the standard thresholds, after a confirmation.
  await form.getByRole("heading", { name: "Advanced" }).click();
  await form.getByRole("button", { name: "Restore standard values" }).click();
  await page.getByRole("alertdialog", { name: "Restore the standard values?" }).getByRole("button", { name: "Restore" }).click();
  await form.getByRole("button", { name: "Save changes" }).click();
  await confirmStepUp(page); // KIN-452: suspending later (70 % → 85 %) weakens the machine's protection
  await expect.poll(async () => (await read()).policy.suspend.cpuAbovePercent).toBe(85);

  // The pause under load off (later protection, so a step-up may be asked again) and on again.
  const pause = form.getByRole("checkbox", { name: /^Pause under load/ });
  await expect(form.getByRole("button", { name: "Save changes" })).toBeEnabled();
  await pause.uncheck();
  await form.getByRole("button", { name: "Save changes" }).click();
  await expect.poll(async () => (await read()).policy.autoSuspend).toBe(false);
  await pause.check();
  await form.getByRole("button", { name: "Save changes" }).click();
  await expect.poll(async () => (await read()).policy.autoSuspend).toBe(true);

  // The schedule: a bad time zone and an empty schedule are refused; a valid window saves.
  const schedule = form.getByRole("region", { name: "Schedule" });
  await schedule.getByRole("radio", { name: "Only on a schedule" }).check();
  await schedule.getByLabel("Time zone").fill("Mars/Olympus");
  await form.getByRole("button", { name: "Save changes" }).click();
  await expect(schedule.getByText("Enter a known time zone name, e.g. Europe/Berlin.")).toBeVisible();
  await schedule.getByLabel("Time zone").fill("Europe/Berlin");
  await schedule.getByRole("button", { name: "Remove window 1" }).click();
  await expect(schedule.getByText("This schedule has no window: the runners will not run until you add one.")).toBeVisible();
  await schedule.getByRole("button", { name: "Add window" }).click();
  await form.getByRole("button", { name: "Save changes" }).click();
  // The notice of the first save may still be there: the server says when the schedule is in.
  await expect.poll(async () => {
    const v = (await (await page.request.get(`/api/runners/${id}/schedule`)).json()) as { schedule: { timezone: string; windows: unknown[] } | null };
    return [v.schedule?.timezone, v.schedule?.windows.length];
  }).toEqual(["Europe/Berlin", 1]);

  // No budget again, then always on, so the rest of the demo run is unchanged.
  await form.getByRole("region", { name: "CI budget" }).getByRole("slider", { name: "CPU", exact: true }).fill("0");
  await page.getByRole("button", { name: "Save changes" }).click();
  await expect.poll(async () => {
    const v = await read();
    return JSON.stringify([v.policy, v.budget.cpuMillis]);
  }).toBe(JSON.stringify([original.policy, 0]));
  await schedule.getByRole("radio", { name: "Always" }).check();
  await form.getByRole("button", { name: "Save changes" }).click();
  await expect(notice(page, "Saved. The machine applies it within seconds.").last()).toBeVisible();
  await expect.poll(async () => ((await (await page.request.get(`/api/runners/${id}/schedule`)).json()) as { schedule: unknown }).schedule).toBeNull();
});

// KIN-623: one notice, the actions that make sense in the head and the rest in the menu, each setting on one line.
test("the runner page says why it stands, asks before an action and edits one setting on its own line", async ({ page }) => {
  await signIn(page);
  const id = "demoghbuild2aaae";
  await page.goto(`/github-runners/${id}`);
  await expect(page.getByRole("region", { name: "Why it is not running" })).toContainText("Low memory");

  // A rare action is in the menu; its effect is said where it is confirmed.
  await page.getByRole("button", { name: /^More actions for / }).click();
  await page.getByRole("menuitem", { name: "Update image" }).click();
  const ask = page.getByRole("alertdialog", { name: /^Update the image of / });
  await expect(ask).toContainText("recreates the container");
  await ask.getByRole("button", { name: "Cancel" }).click();
  await expect(ask).toBeHidden();

  const settings = page.getByRole("region", { name: "Settings of this runner" });
  await settings.getByText("More settings").click();
  const line = settings.locator("details.gh-line", { has: page.getByRole("heading", { name: "Priority" }) });
  await expect(line.locator("summary")).toContainText("30");
  await line.locator("summary").click();
  const exact = line.getByRole("spinbutton", { name: "Priority: exact value" });
  await exact.fill("35");
  await exact.press("Tab");
  // Closed, the line keeps what was typed and says it is not saved.
  await line.locator("summary").click();
  await expect(line.locator("summary")).toContainText("Unsaved changes");
  await line.locator("summary").click();
  await expect(exact).toHaveValue("35");
  await line.getByRole("button", { name: "Save priority" }).click();
  await expect(notice(page, /^Settings of .* saved\.$/)).toBeVisible();
  await expect(line.locator("summary")).toContainText("35");
  await expect(line.locator("summary")).not.toContainText("Unsaved changes");

  // At 320 px nothing runs off the side, with a line open (KIN-623).
  await page.setViewportSize({ width: 320, height: 700 });
  await settings.locator("details > summary").first().press("Enter");
  await expect(settings.getByRole("slider", { name: "CPU limit" })).toBeVisible();
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
});

test("bulk start and stop, then force-stop and remove with a step-up, from the runner list", async ({ page }) => {
  await signIn(page);
  const node = await serverId(page);
  const all = await ghRunners(page);
  const seeded = all.filter((r) => r.id === "demoghbuild2aaac" || r.id === "demoghbuild2aaad");
  expect(seeded).toHaveLength(2);
  const deployed = all.filter((r) => r.nodeId === node && !r.id.startsWith("demogh"));
  expect(deployed.length).toBeGreaterThanOrEqual(4);

  await page.goto("/github-runners");
  const table = page.getByRole("table", { name: "Runners" });
  const bar = page.getByRole("group", { name: "Actions on the selected runners" });
  const pick = async (rs: ApiRunner[]) => {
    for (const r of rs) await table.getByRole("checkbox", { name: `Select ${r.name}` }).check();
    await expect(bar.getByText(`${rs.length} selected`)).toBeVisible();
  };
  const bulk = async (action: string, title: string) => {
    await bar.getByRole("button", { name: action, exact: true }).click();
    const dialog = page.getByRole("alertdialog", { name: title });
    await expect(dialog).toBeVisible();
    await dialog.getByRole("button", { name: action, exact: true }).click();
  };

  // Stop: the confirmation names the runners; the runners stay stopped by the owner.
  await pick(seeded);
  await bar.getByRole("button", { name: "Stop selected", exact: true }).click();
  const stop = page.getByRole("alertdialog", { name: "Stop 2 runners?" });
  for (const r of seeded) await expect(stop.getByText(r.name)).toBeVisible();
  await stop.getByRole("button", { name: "Stop selected", exact: true }).click();
  await expect(notice(page, "2 runners: request sent.")).toBeVisible();
  await expect.poll(async () => (await ghRunners(page)).filter((r) => seeded.some((s) => s.id === r.id) && r.manualOff).length).toBe(2);
  await expect(table.getByRole("row").filter({ hasText: seeded[0]!.name })).toContainText("Operation running: Stopping");

  // Started again at once, they are refused: the stop holds each runner's operation lock until its server reports
  // back (the demo has no agent), and the list says which runners were not sent and why.
  await page.reload();
  await pick(seeded);
  await bulk("Start selected", "Start 2 runners?");
  const failed = page.getByRole("alert").filter({ hasText: "Not sent to every runner:" });
  await expect(failed).toBeVisible();
  for (const r of seeded) await expect(failed).toContainText(`${r.name}: another operation is running`);

  // A runner without an operation in flight starts: the seeded one the owner had stopped.
  await page.reload();
  const off = all.find((r) => r.id === "demoghbuild2aaaf")!;
  await pick([off]);
  await bulk("Start selected", "Start 1 runner?");
  await expect(notice(page, "1 runner: request sent.")).toBeVisible();
  await expect.poll(async () => (await ghRunners(page)).find((r) => r.id === off.id)?.manualOff).toBe(false);

  // Force-stop needs a step-up: two of the runners the deploy tests created.
  const [forced, removed] = [deployed.slice(0, 2), deployed.slice(2)];
  await page.reload();
  await pick(forced);
  await bulk("Force-stop selected", "Force-stop 2 runners?");
  await confirmStepUp(page);
  await expect(notice(page, "2 runners: request sent.")).toBeVisible();
  await expect.poll(async () => (await ghRunners(page)).filter((r) => forced.some((f) => f.id === r.id) && r.manualOff).length).toBe(2);

  // Remove the others: a step-up, then they are being removed.
  await page.reload();
  await pick(removed);
  await bulk("Remove selected", `Remove ${removed.length} runners?`);
  await confirmStepUp(page);
  await expect(notice(page, `${removed.length} runners: request sent.`)).toBeVisible();
  await expect.poll(async () => (await ghRunners(page)).filter((r) => removed.some((d) => d.id === r.id) && r.desired !== "removed").length).toBe(0);
});
