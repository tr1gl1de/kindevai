import { expect, test } from "@playwright/test";
import { createHmac, randomUUID } from "node:crypto";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { translate } from "./docs/guide";
import { EmptyPanel, FakeGitHub, MACHINE_IP, Machine, type Pull } from "./support/firstRun";
import { fetchConfirmed, confirmStepUps } from "./support/stepUp";
import { notice } from "./support/flow";

// KIN-328: one task in two private repositories of a free plan, backend and frontend, where the frontend needs the backend
// first. Panel and runner are the real binaries with real git; GitHub and Claude Code are fakes (support/firstRun.ts). On the
// way: red CI in one repository (nothing is merged), the repaired code asks the Owner again (nothing is merged), then a
// refused second merge (the page says what is in and what is not). KIN-514: the plan starts unasked; the merge waits.
test.use({ actionTimeout: 20_000 });

const PASSWORD = "four random words here";
const WEBHOOK_SECRET = "flow-webhook-secret-0123456789";
const API = "acme/shop-api";
const WEB = "acme/shop-web";
const CONTRACT = "GET /orders/{id} returns deliveryDate (ISO 8601) or null";

/** Claude Code in its roles. The frontend's first attempt leaves a bug that only CI finds. */
const ANSWERS = `
if (prompt.includes("You are the planner")) {
  result = { risk: "L2", maxParallel: 2, summary: "Show the delivery date on the order page", contracts: ["${CONTRACT}"],
    repositories: [{ repository: "${API}", why: "Returns the delivery date" }, { repository: "${WEB}", why: "Shows it on the order page" }],
    steps: [
      { key: "page", title: "Show the date", repository: "${WEB}", role: "implementer", scope: ["**"], dependsOn: ["endpoint"], capabilities: [] },
      { key: "endpoint", title: "Return the date", repository: "${API}", role: "implementer", scope: ["**"], dependsOn: [], capabilities: [] },
    ] };
} else if (prompt.includes("You are the reviewer")) {
  result = { verdict: "approve", summary: "Fine.", findings: [] };
} else if (prompt.includes("Repository: ${API}")) {
  fs.writeFileSync("orders.txt", "deliveryDate\\n");
  result = { summary: "The order has deliveryDate now; it is null before dispatch.", docs: [], openQuestions: [], docsNotApplicable: "internal" };
} else {
  const fixing = prompt.includes("CI failed on the published branch");
  fs.writeFileSync("page.txt", fixing ? "date, or a dash for null\\n" : "date\\n");
  result = { summary: fixing ? "Null is shown as a dash." : "The page shows the date.", docs: [], openQuestions: [], docsNotApplicable: "internal" };
}`;

let dir = "";
let github: FakeGitHub;
let panel: EmptyPanel;
let machine: Machine;

test.beforeEach(async () => {
  dir = mkdtempSync(path.join(tmpdir(), "kindevai-several-"));
  github = new FakeGitHub(path.join(dir, "github"), [{ name: API, description: "Orders and payments" }, { name: WEB, description: "The shop's pages" }]);
  github.installed = true;
  for (const r of [API, WEB]) github.createBranch("dev", r);
  await github.start();
  panel = new EmptyPanel(path.join(dir, "panel"), github);
  await panel.start();
  machine = new Machine(path.join(dir, "machine"), github, ANSWERS);
  machine.signIn();
});
test.afterEach(async () => {
  await machine?.stop();
  await panel?.stop();
  github?.stop();
  rmSync(dir, { recursive: true, force: true });
});

interface Detail {
  task: { id: string; state: string; reason?: string };
  pullRequests: { repository: string; number?: number; ci?: string; merge?: string; mergeWaitsForOthers?: boolean }[];
}

test("one task in two repositories: red CI merges nothing, a refused second merge is told plainly", async ({ page }) => {
  await confirmStepUps(page, PASSWORD); // KIN-442: the panel asks for a step-up before guarded actions
  test.setTimeout(300_000);
  const call = async <T>(method: string, at: string, data?: unknown): Promise<T> => {
    const res = await fetchConfirmed(page.request, panel.url, at, { method, data }, PASSWORD);
    expect(res.ok(), `${method} ${at}: ${res.status()} ${await res.text()}`).toBe(true);
    return (res.status() === 204 ? undefined : await res.json()) as T;
  };
  /** The same, asked again until it holds. */
  const until = <T>(what: string, read: () => Promise<T>, ok: (v: T) => boolean) => {
    let last: T;
    return expect.poll(async () => ok((last = await read())), { message: what, timeout: 120_000, intervals: [500] }).toBe(true).then(() => last);
  };

  // A panel with GitHub, the project with its two repositories, and a machine.
  await call("POST", "/api/setup", { token: panel.setupToken(), login: "maria", password: PASSWORD, platformName: "Acme" });
  await call("POST", "/api/auth/login", { login: "maria", password: PASSWORD });
  await call("PUT", "/api/integrations/github", { appId: "4242", privateKey: github.appKey, webhookSecret: WEBHOOK_SECRET });
  const { id: project } = await call<{ id: string }>("POST", "/api/projects", { name: "Shop", slug: "shop" });
  const repositories = `/api/projects/${project}/repositories`;
  await call("POST", `${repositories}/batch`, { repositories: [{ owner: "acme", name: "shop-api", role: "backend" }, { owner: "acme", name: "shop-web", role: "frontend" }] });
  type Registered = { id: string; fullName: string; description: string; github: { sync: { status: string }; noBranchRules?: boolean } };
  const { repositories: read } = await until("the repositories are read from GitHub", () => call<{ repositories: Registered[] }>("GET", `/api/projects/${project}/integrations`),
    (p) => p.repositories.length === 2 && p.repositories.every((r) => r.github.sync.status === "ok"));
  expect(read.map((r) => [r.fullName, r.description, r.github.noBranchRules])).toEqual([[API, "Orders and payments", true], [WEB, "The shop's pages", true]]);
  await call("PUT", `${repositories}/${read[1]!.id}`, { integrationBranch: "dev", main: true });
  const { token } = await call<{ token: string }>("POST", "/api/runners/enrollment-tokens");
  machine.install(panel.url, token);
  const [runner] = await until("the machine asks to be approved", () => call<{ id: string }[]>("GET", "/api/runners"), (rs) => rs.length === 1);
  await call("POST", `/api/runners/${runner!.id}/approve`, { projectIds: [project] });
  type Check = { runnerId: string; supported: boolean; routes: { observedIpv4?: string }[] };
  // KIN-454: the address can be measured before the runner reports that its agent runs the check (409 agent_update_required).
  await until("the machine's address is measured and the runner can check it", () => call<Check[]>("GET", "/api/network/runner-checks"), (cs) => {
    const check = cs.find((c) => c.runnerId === runner!.id);
    return !!check?.routes.length && check.supported;
  });
  // The address may be measured before the runner has said what it can do, and the check needs both.
  await until("the runner says what it can do", () => call<{ runners: { supported: boolean }[] }>("GET", `/api/projects/${project}/read-access`), (a) => !!a.runners[0]?.supported);
  await call("PUT", `/api/network/runner-checks/${runner!.id}`, { mode: "check", ipv4: MACHINE_IP });

  // CI answers by what is on the branch: the page without a dash for null is red.
  let webhook = "";
  github.ci = (repository, sha) => {
    const broken = repository === WEB && github.files(sha, WEB).includes("page.txt") && !fixed(sha); // dev has no page yet: green
    if (webhook !== "") return broken ? "failure" : "success";
    return "in_progress";
  };
  const fixed = (sha: string) => github.read(sha, "page.txt", WEB).includes("dash");
  github.refuseMerge.add(WEB); // from the start: the platform also looks by itself, not only when a webhook tells it
  // The task is planned in the main repository; the planner knows the other one by its description.
  const { task } = await call<Detail>("POST", "/api/tasks", { projectId: project, title: "Show the delivery date on the order page" });
  const detail = () => call<Detail>("GET", `/api/tasks/${task.id}`);
  await call("POST", `/api/tasks/${task.id}/plan`, {});
  await until("the plan starts unasked", () => Promise.resolve(machine.prompts()), (p) => p.length > 0);
  const planner = machine.prompts()[0]!;
  expect(planner).toContain(`a checkout of ${WEB}`);
  expect(planner).toContain(`${API} [backend]: Orders and payments`);

  const t = words("en");
  type Asked = { id: string; scope: string; state: string };
  const approvals = () => call<Asked[]>("GET", `/api/approvals?taskId=${task.id}`);
  const openApproval = async () => {
    await page.goto(`${panel.url}/approvals`);
    await page.getByRole("link", { name: new RegExp(`\\(${t("approvals.scope_integrate_dev")}:`) }).click();
    await page.getByRole("button", { name: t("approvals.approve", { number: 1 }) }).waitFor();
  };
  const approve = async () => {
    await page.waitForTimeout(700); // a press as the button appears is ignored on purpose (KIN-277)
    await page.getByRole("button", { name: t("approvals.approve", { number: 1 }) }).click();
    await expect(notice(page, t("approvals.approved"))).toBeVisible();
  };

  // Backend first, then the frontend, which is told the contract and what the backend did.
  await until("both pull requests are open", detail, (d) => d.task.state === "VERIFYING" && d.pullRequests.filter((p) => p.number).length === 2);
  const told = (repository: string) => machine.prompts().find((p) => p.includes("You are the implementer") && p.includes(`Repository: ${repository} `))!;
  expect(machine.prompts().indexOf(told(API))).toBeLessThan(machine.prompts().indexOf(told(WEB)));
  expect(told(API)).not.toContain("Done before this step");
  expect(told(WEB)).toContain(CONTRACT);
  expect(told(WEB)).toContain("The order has deliveryDate now; it is null before dispatch.");
  const [api, web] = [API, WEB].map((r) => github.pulls.find((p) => p.repository === r)!) as [Pull, Pull];
  await expect.poll(() => api.body, { timeout: 30_000 }).toContain(`1. **this pull request**\n2. ${WEB}#1`);
  await expect.poll(() => web.body, { timeout: 30_000 }).toContain(`1. ${API}#1\n2. **this pull request**`);

  // One approval covers both repositories. The Owner sees which of them the plan changes and why, and approves the merge.
  await until("the merge is asked for", approvals, (as) => as.some((x) => x.state === "pending"));
  expect((await approvals()).map((x) => [x.scope, x.state])).toEqual([["integrate_dev", "pending"]]); // no start was asked
  await openApproval();
  await expect(page.getByText(t("tasks.planRepositories_other", { count: 2 }))).toBeVisible();
  await expect(page.getByText("Returns the delivery date")).toBeVisible();
  await expect(page.getByText("Shows it on the order page")).toBeVisible();
  await approve();

  /** GitHub reports that the checks on the pull request's head have finished, and how. */
  const checksDone = async (pull: Pull) => {
    webhook = randomUUID();
    const sha = github.head(pull.head.ref, pull.repository);
    const body = JSON.stringify({
      action: "completed", repository: { full_name: pull.repository }, installation: { id: 7 },
      check_suite: { head_branch: pull.head.ref, head_sha: sha, status: "completed", conclusion: github.ci(pull.repository, sha), pull_requests: [{ number: pull.number }] },
    });
    const res = await page.request.post(`${panel.url}/api/webhooks/github`, {
      data: Buffer.from(body),
      headers: { "Content-Type": "application/json", "X-GitHub-Event": "check_suite", "X-GitHub-Delivery": webhook, "X-Hub-Signature-256": `sha256=${createHmac("sha256", WEBHOOK_SECRET).update(body).digest("hex")}` },
    });
    expect(res.ok(), await res.text()).toBe(true);
  };

  // Red CI in the frontend: the green backend is not merged; the agent repairs the frontend.
  await checksDone(api);
  await until("the green pull request waits for the other", detail, (d) => !!d.pullRequests.find((p) => p.repository === API)?.mergeWaitsForOthers);
  expect(github.merges).toEqual([]);
  const red = github.head(web.head.ref, WEB);
  expect(fixed(red)).toBe(false);
  await checksDone(web);
  await expect.poll(() => github.head(web.head.ref, WEB), { timeout: 120_000 }).not.toBe(red);
  expect(fixed(github.head(web.head.ref, WEB))).toBe(true);
  expect(github.merges).toEqual([]);
  const repair = machine.prompts().filter((p) => p.includes("You are the implementer")).at(-1)!;
  expect(repair).toContain("CI failed on the published branch");
  expect(repair).toContain(CONTRACT);

  // Both are green now; GitHub takes the backend and refuses the frontend. The platform takes the new head in once the step
  // has published it, so the checks are reported after that.
  await until("the repaired head is verified", detail, (d) => d.task.state !== "RUNNING");
  await checksDone(web);
  await checksDone(api);
  // KIN-514: the approval was for the code before the repair. Green in both repositories, neither is merged without a
  // new one.
  await until("the merge of the repaired code is asked for", approvals, (as) => as.some((x) => x.state === "pending"));
  await checksDone(web);
  await checksDone(api);
  expect(github.merges).toEqual([]);
  await openApproval();
  await approve();
  const stuck = await until("the task waits for the Owner", detail, (d) => d.task.state === "BLOCKED");
  expect(github.merges).toEqual([`${API}#1`]);
  expect(github.read("dev", "orders.txt", API)).toBe("deliveryDate\n");
  expect(github.files("dev", WEB)).toEqual(["README.md"]);
  expect(stuck.task.reason).toContain(`Merged and staying merged: ${API}#1. Not merged: ${WEB}#1.`);

  // The page says so in both languages, and what to do.
  for (const lang of ["ru", "en"] as const) {
    const say = words(lang);
    await page.goto(panel.url);
    await page.evaluate(([key, value]) => window.localStorage.setItem(key!, value!), ["kindevai.locale", lang]);
    await page.goto(`${panel.url}/tasks/${task.id}#ci`);
    const partly = page.getByRole("region", { name: say("tasks.partlyTitle", { merged: 1, total: 2 }) });
    await expect(partly).toContainText(`${API}#1`);
    await expect(partly).toContainText(`${WEB}#1`);
    await expect(partly).toContainText(say("tasks.partlyByHand"));
  }

  // The Owner merges it on GitHub, as the page suggests, and retries: the task finds it merged and is done.
  github.merge(web);
  await page.getByRole("button", { name: t("tasks.retryMerge") }).first().click();
  await page.getByRole("alertdialog").getByRole("button", { name: t("tasks.retryMerge") }).click();
  await until("the task is completed", detail, (d) => d.task.state === "COMPLETED");
  expect(github.merges).toEqual([`${API}#1`, `${WEB}#1`]);
  expect(github.read("dev", "page.txt", WEB)).toBe("date, or a dash for null\n");
  for (const r of [API, WEB]) expect(github.read("main", "README.md", r)).toBe(`# ${r}\n`);
  expect(github.writes.filter((w) => /\bmain\b|\bmaster\b/.test(w))).toEqual([]);
});

function words(lang: "en" | "ru") {
  const text = translate(lang);
  return (key: string, values: Record<string, string | number> = {}) => text(key).replace(/\{\{(\w+)\}\}/g, (_, name: string) => String(values[name]));
}
