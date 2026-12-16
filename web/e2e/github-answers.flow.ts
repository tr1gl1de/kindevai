import { expect, test, type Page } from "@playwright/test";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { translate } from "./docs/guide";
import { EmptyPanel, FakeGitHub } from "./support/firstRun";
import { fetchConfirmed, confirmStepUps } from "./support/stepUp";

// KIN-362: repositories as people have them, in the setup guide and on the project's page. The panel is the real binary; GitHub
// answers as the real one does (support/firstRun.ts): private and Free, master renamed to main, a renamed repository, an
// empty one, one without dev. The way from there to a merged task is first-run.flow.ts and several-repositories.flow.ts.
test.use({ actionTimeout: 20_000 });

const PASSWORD = "four random words here";
let dir = "";
let github: FakeGitHub;
let panel: EmptyPanel;

test.beforeEach(async () => {
  dir = mkdtempSync(path.join(tmpdir(), "kindevai-answers-"));
  github = new FakeGitHub(path.join(dir, "github"), [{ name: "acme/shop" }, { name: "acme/empty", empty: true }, { name: "acme/orders" }]);
  github.installed = true;
  await github.start();
  panel = new EmptyPanel(path.join(dir, "panel"), github);
  await panel.start();
});
test.afterEach(async () => {
  await panel?.stop();
  github?.stop();
  rmSync(dir, { recursive: true, force: true });
});

for (const lang of ["en", "ru"] as const) {
  const text = translate(lang);
  const t = (key: string, values: Record<string, string | number> = {}) => text(key).replace(/\{\{(\w+)\}\}/g, (_, name: string) => String(values[name]));
  /** Pictures of the states, for a person: SHOTS=<directory>. */
  const shot = async (page: Page, name: string) => {
    if (process.env.SHOTS) await page.screenshot({ path: path.join(process.env.SHOTS, `${lang}-${name}.png`), fullPage: true });
  };

  test(`repositories as they are on GitHub: ${lang}`, async ({ page }) => {
    await confirmStepUps(page, PASSWORD); // KIN-442: the panel asks for a step-up before guarded actions
    test.setTimeout(180_000);
    await page.addInitScript(([key, value]) => window.localStorage.setItem(key!, value!), ["kindevai.locale", lang]);
    const call = async <T>(method: string, at: string, data?: unknown): Promise<T> => {
      const res = await fetchConfirmed(page.request, panel.url, at, { method, data }, PASSWORD);
      expect(res.ok(), `${method} ${at}: ${res.status()} ${await res.text()}`).toBe(true);
      return (res.status() === 204 ? undefined : await res.json()) as T;
    };
    const main = page.getByRole("main");
    const button = (name: string) => main.getByRole("button", { name, exact: true });
    await call("POST", "/api/setup", { token: panel.setupToken(), login: "maria", password: PASSWORD, platformName: "Acme" });
    await call("POST", "/api/auth/login", { login: "maria", password: PASSWORD });
    await call("PUT", "/api/integrations/github", { appId: "4242", privateKey: github.appKey, webhookSecret: "flow-webhook-secret-0123456789" });
    await call("POST", "/api/integrations/github/check");

    // The setup guide: chosen under the name the list still has, renamed on GitHub before the panel reads it.
    await page.goto(`${panel.url}/setup`);
    const list = main.getByLabel(t("setupGuide.repository"), { exact: true });
    await expect(list.getByRole("option", { name: "acme/shop" })).toBeAttached({ timeout: 60_000 });
    await list.selectOption("acme/shop");
    github.rename("acme/shop", "acme/online-shop");
    await button(t("setupGuide.useRepository")).click();
    await expect(main.getByText(t("github.code_renamedTo", { repo: "acme/online-shop" }))).toBeVisible({ timeout: 30_000 });
    await shot(page, "guide-renamed");
    const projects = await call<{ id: string }[]>("GET", "/api/projects");
    const project = projects[0]!.id;
    type Registered = { id: string; fullName: string; github: { sync: { status: string; code?: string }; unprotected: string[]; branchMissing: boolean } };
    const registered = async () => (await call<{ repositories: Registered[] }>("GET", `/api/projects/${project}/integrations`)).repositories;
    expect((await registered()).map((r) => r.fullName)).toEqual(["acme/shop"]); // nothing switched by itself
    await button(t("github.renamedUseLabel", { repo: "acme/online-shop" })).click();

    // master was renamed to main there, and dev is not there: the panel creates it.
    await expect(main.getByText(t("setupGuide.branchMissing", { repo: "acme/online-shop", branch: "dev" }))).toBeVisible({ timeout: 30_000 });
    await shot(page, "guide-no-dev");
    await button(t("setupGuide.branchMake", { branch: "dev" })).click();
    await expect(main.getByText(t("setupGuide.stepDone"))).toBeVisible({ timeout: 30_000 });
    await shot(page, "guide-done");
    const [shop] = await registered();
    expect(shop).toMatchObject({ fullName: "acme/online-shop", github: { sync: { status: "ok" }, unprotected: ["main"], branchMissing: false } });
    expect(github.head("dev", "acme/online-shop")).toBe(github.head("main", "acme/online-shop"));

    // The project's page: an empty repository, and one renamed after it was connected.
    for (const name of ["empty", "orders"]) await call("POST", `/api/projects/${project}/repositories`, { owner: "acme", name });
    const read = (name: string, want: string) => expect.poll(async () => (await registered()).find((r) => r.fullName === name)?.github.sync.status, { timeout: 30_000 }).toBe(want);
    await read("acme/empty", "ok");
    await read("acme/orders", "ok");
    const empty = (await registered()).find((r) => r.fullName === "acme/empty")!;
    expect(empty.github).toMatchObject({ unprotected: [], branchMissing: true });
    github.rename("acme/orders", "acme/billing");
    const orders = (await registered()).find((r) => r.fullName === "acme/orders")!;
    await call("PUT", `/api/projects/${project}/repositories/${orders.id}`, { integrationBranch: "dev", testCommand: "make test", role: "backend" });
    await call("POST", `/api/projects/${project}/repositories/${orders.id}/sync`);
    await page.goto(`${panel.url}/projects/${project}/repositories`);
    const renamed = main.getByRole("listitem").filter({ hasText: t("github.code_renamedTo", { repo: "acme/billing" }) });
    await expect(renamed).toBeVisible({ timeout: 30_000 });
    await expect(main.getByText(t("setupGuide.branchMissing", { repo: "acme/empty", branch: "dev" }))).toBeVisible();
    await shot(page, "project-renamed");
    await renamed.getByRole("button", { name: t("github.renamedUseLabel", { repo: "acme/billing" }) }).click();
    await expect.poll(async () => (await registered()).map((r) => r.fullName).sort(), { timeout: 30_000 }).toEqual(["acme/billing", "acme/empty", "acme/online-shop"]);
    await read("acme/billing", "ok");
    expect((await registered()).find((r) => r.fullName === "acme/billing")).toMatchObject({ testCommand: "make test", role: "backend" });
    await expect(renamed).toHaveCount(0);
    await shot(page, "project-after");
    expect(github.writes.filter((w) => /\bmain\b|\bmaster\b/.test(w))).toEqual([]);

    // Nothing tells the Owner to try later what never gets better.
    await expect(main.getByText(/HTTP 30\d/)).toHaveCount(0);
  });

  test(`an empty repository in the setup guide: ${lang}`, async ({ page }) => {
    await confirmStepUps(page, PASSWORD); // KIN-442: the panel asks for a step-up before guarded actions
    test.setTimeout(120_000);
    await page.addInitScript(([key, value]) => window.localStorage.setItem(key!, value!), ["kindevai.locale", lang]);
    const post = (at: string, data?: unknown, method = "POST") => fetchConfirmed(page.request, panel.url, at, { method, data }, PASSWORD);
    const main = page.getByRole("main");
    await post("/api/setup", { token: panel.setupToken(), login: "maria", password: PASSWORD, platformName: "Acme" });
    await post("/api/auth/login", { login: "maria", password: PASSWORD });
    await post("/api/integrations/github", { appId: "4242", privateKey: github.appKey, webhookSecret: "flow-webhook-secret-0123456789" }, "PUT");
    await post("/api/integrations/github/check");
    await page.goto(`${panel.url}/setup`);
    const list = main.getByLabel(t("setupGuide.repository"), { exact: true });
    await expect(list.getByRole("option", { name: "acme/empty" })).toBeAttached({ timeout: 60_000 });
    await list.selectOption("acme/empty");
    await main.getByRole("button", { name: t("setupGuide.useRepository"), exact: true }).click();
    await main.getByRole("button", { name: t("setupGuide.branchMake", { branch: "dev" }), exact: true }).click({ timeout: 30_000 });
    await expect(main.getByRole("alert").filter({ hasText: t("setupGuide.branchError_empty") })).toBeVisible({ timeout: 30_000 });
    await shot(page, "guide-empty");
    expect(github.writes.filter((w) => w.includes("/git/refs"))).toEqual([]);
  });
}
