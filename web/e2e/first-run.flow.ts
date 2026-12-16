import { expect, test, type Page } from "@playwright/test";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { translate } from "./docs/guide";
import { EmptyPanel, FakeGitHub, MACHINE_IP, Machine } from "./support/firstRun";
import { confirmStepUps } from "./support/stepUp";

// KIN-282, the epic's main scenario: from an empty panel to the pull request of the first task, only with what the guide
// shows. Panel and runner are the real binaries; GitHub and Claude Code are fakes (support/firstRun.ts). EN confirms the
// machine's address, RU skips the check.
test.use({ actionTimeout: 20_000, permissions: ["clipboard-read", "clipboard-write"] });

const PASSWORD = "four random words here";
let dir = "";
let github: FakeGitHub;
let panel: EmptyPanel;
let machine: Machine;

test.beforeEach(async () => {
  dir = mkdtempSync(path.join(tmpdir(), "kindevai-first-run-"));
  github = new FakeGitHub(path.join(dir, "github"));
  await github.start();
  panel = new EmptyPanel(path.join(dir, "panel"), github);
  await panel.start();
  machine = new Machine(path.join(dir, "machine"), github);
});
test.afterEach(async () => {
  await machine?.stop();
  await panel?.stop();
  github?.stop();
  rmSync(dir, { recursive: true, force: true });
});

/** GitHub's own pages, as far as the Owner meets them. */
async function githubPages(page: Page) {
  await page.context().route("https://github.com/**", async (route) => {
    const url = new URL(route.request().url());
    const html = (body: string) => route.fulfill({ contentType: "text/html", body: `<!doctype html><title>GitHub</title>${body}` });
    if (url.pathname === "/settings/apps/new") {
      const back = new URL("/integrations/github/callback", panel.url);
      back.searchParams.set("code", "one-time-code");
      back.searchParams.set("state", url.searchParams.get("state") ?? "");
      return html(`<a href="${back.href.replaceAll("&", "&amp;")}">Create GitHub App</a>`);
    }
    if (url.pathname.endsWith("/installations/new")) {
      github.installed = true;
      return html("Installed");
    }
    if (url.pathname.endsWith("/branches")) {
      github.createBranch("dev");
      return html("Branch created");
    }
    return html("GitHub");
  });
}

for (const lang of ["en", "ru"] as const) {
  test(`from an empty panel to the first pull request: ${lang}`, async ({ page }) => {
    await confirmStepUps(page, PASSWORD); // KIN-442: the panel asks for a step-up before guarded actions
    test.setTimeout(240_000);
    const text = translate(lang);
    const t = (key: string, values: Record<string, string | number> = {}) => text(key).replace(/\{\{(\w+)\}\}/g, (_, name: string) => String(values[name]));
    await page.addInitScript(([key, value]) => window.localStorage.setItem(key!, value!), ["kindevai.locale", lang]);
    await githubPages(page);
    const main = page.getByRole("main");
    const button = (key: string) => main.getByRole("button", { name: t(key), exact: true });
    /** The open step got done by itself; on to the next one. */
    const next = async (done: string) => {
      await expect(main.getByRole("heading", { level: 2, name: t(`setupGuide.done_${done}`) })).toBeVisible({ timeout: 60_000 });
      await expect(main.getByText(t("setupGuide.stepDone"))).toBeVisible();
      await button("setupGuide.continue").click();
    };
    const stepUp = async () => {
      const dialog = page.getByRole("alertdialog");
      await dialog.locator('input[type="password"]').fill(PASSWORD);
      await page.keyboard.press("Enter");
    };
    /** A link of the guide opens GitHub in a new tab; the Owner does what it says there and comes back. */
    const onGitHub = async (name: string) => {
      const tab = page.context().waitForEvent("page");
      await main.getByRole("link", { name }).click();
      const opened = await tab;
      await opened.waitForLoadState();
      await opened.close();
    };

    // 1. The Owner.
    await page.goto(panel.url);
    await page.getByLabel(t("setup.token"), { exact: true }).fill(panel.setupToken());
    await page.getByLabel(t("setup.login"), { exact: true }).fill("maria");
    await page.getByLabel(t("setup.password"), { exact: true }).fill(PASSWORD);
    await page.getByLabel(t("setup.passwordRepeat"), { exact: true }).fill(PASSWORD);
    await page.getByLabel(t("setup.platformName"), { exact: true }).fill("Acme");
    await page.getByRole("button", { name: t("setup.submit") }).click();
    await expect(page.getByRole("heading", { level: 1, name: t("setupGuide.title") })).toBeVisible();
    const reminder = page.getByRole("navigation").getByRole("link", { name: t("setupGuide.menuTitle", { done: 1, total: 6 }) });
    await expect(reminder).toBeVisible();

    // 2. GitHub in one click, then the App on the repository.
    await button("githubConnect.connect").click();
    await stepUp();
    await page.getByRole("link", { name: "Create GitHub App" }).click();
    await expect(main.getByText(t("githubConnect.notInstalledTitle"))).toBeVisible({ timeout: 30_000 });
    await onGitHub(t("githubConnect.install"));
    await expect(async () => {
      if (await button("githubConnect.checkAgain").isVisible()) await button("githubConnect.checkAgain").click();
      await expect(main.getByText(t("setupGuide.stepDone"))).toBeVisible({ timeout: 3_000 });
    }).toPass();
    await next("github");

    // 3. The repository from the list. Its branch for the agents is missing: EN has the panel create it, RU does it on GitHub.
    await main.getByLabel(t("setupGuide.repository"), { exact: true }).selectOption("acme/online-shop");
    await expect(main.getByLabel(t("setupGuide.projectName"), { exact: true })).toHaveValue("Online shop");
    await button("setupGuide.useRepository").click();
    await expect(main.getByText(t("setupGuide.branchMissing", { repo: "acme/online-shop", branch: "dev" }))).toBeVisible({ timeout: 30_000 });
    if (lang === "en") { // the panel creates it (KIN-308)
      await main.getByRole("button", { name: t("setupGuide.branchMake", { branch: "dev" }) }).click();
    } else {
      await onGitHub(t("setupGuide.branchOpen"));
      await button("githubConnect.checkAgain").click();
    }
    await next("project");

    // 4. The machine: the command, the token, the fingerprint, the address its AI traffic leaves from.
    await button("setupGuide.showCommand").click();
    await expect(main.getByText(new RegExp(`runner --server '?${panel.url}`))).toBeVisible();
    await button("runners.copyToken").click();
    const copied = () => page.evaluate(() => navigator.clipboard.readText());
    await expect.poll(copied).not.toBe("");
    const fingerprint = machine.install(panel.url, await copied());
    await expect(main.locator(".fingerprint")).toHaveText(fingerprint, { timeout: 20_000 });
    await expect(main.getByRole("checkbox", { name: "Online shop" })).toBeChecked();
    await button("runners.approve").click();
    await expect(main.getByRole("heading", { name: t("egressCheck.title") })).toBeVisible({ timeout: 60_000 });
    if (lang === "en") {
      await main.getByRole("button", { name: t("egressCheck.confirm", { ip: MACHINE_IP }) }).click({ timeout: 60_000 });
    } else {
      await main.getByRole("checkbox", { name: t("egressCheck.skip") }).click();
      await page.getByRole("alertdialog").getByRole("button", { name: t("egressCheck.skipConfirm") }).click();
      await stepUp();
    }
    await next("machine");

    // 5. Claude Code is there but not signed in.
    await expect(main.getByText("claude setup-token")).toBeVisible({ timeout: 60_000 });
    machine.signIn();
    await next("cli");

    // 6. The sample task: the plan waits for the Owner, the pull request ends the guide, nothing is merged.
    await button("setupGuide.sampleStart").click();
    await expect(page).toHaveURL(/\/tasks\/[^/]+$/);
    await page.getByRole("navigation").getByRole("link", { name: t("setupGuide.menuTitle", { done: 5, total: 6 }) }).click();
    await main.getByRole("link", { name: t("setupGuide.sampleApprove") }).click({ timeout: 90_000 });
    expect(github.pulls).toEqual([]);
    const approve = page.getByRole("button", { name: t("approvals.approve", { number: 1 }) });
    await approve.waitFor();
    await page.waitForTimeout(700); // a press as the button appears is ignored on purpose (KIN-277)
    await approve.click();
    await expect(page.getByText(t("approvals.approved"))).toBeVisible();
    await page.goto(`${panel.url}/setup`);
    await expect(page.getByRole("heading", { level: 1, name: t("setupGuide.allSetTitle") })).toBeVisible({ timeout: 120_000 });
    await expect(main.getByRole("link", { name: t("setupGuide.openPullRequest") })).toHaveAttribute("href", "https://github.com/acme/online-shop/pull/1");
    await expect(page.getByRole("link", { name: /^(Setup|Настройка): \d/ })).toHaveCount(0);

    expect(github.pulls).toHaveLength(1);
    expect(github.pulls[0]!.base.ref).toBe("dev");
    expect(github.read(github.pulls[0]!.head.ref, "README.md")).toContain("## Project overview");
    expect(github.read("main", "README.md")).toBe("# Online shop\n");
    expect(github.read("dev", "README.md")).toBe("# Online shop\n");
    const writes = github.writes.filter((w) => !w.includes("/app-manifests/"));
    expect(writes.filter((w) => /\/merge|\bmain\b|\bmaster\b/.test(w))).toEqual([]);
  });
}
