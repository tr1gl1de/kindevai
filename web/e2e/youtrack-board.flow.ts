import { expect, test } from "@playwright/test";
import { mkdirSync, mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { translate } from "./docs/guide";
import { EmptyPanel, FakeGitHub, MACHINE_IP, Machine } from "./support/firstRun";
import { FakeYouTrack } from "./support/youtrack";
import { confirmStepUps, fetchConfirmed } from "./support/stepUp";
import { notice } from "./support/flow";

// KIN-382: an issue of YouTrack goes the whole way from the panel's board: run, plan, pull request, approval, merge, and its
// state and comments in YouTrack. KIN-514: the plan starts unasked; under the default autonomy the Owner is asked for the
// merge alone (a start that waits for the Owner is in member-starts.flow.ts). Panel and runner are the real binaries with
// real git; YouTrack, GitHub and Claude Code are fakes. On the way a card is moved by hand, once refused by a workflow rule.
test.use({ actionTimeout: 20_000 });

const PASSWORD = "four random words here";
const REPOSITORY = "acme/online-shop";
const RULE = "Say what blocks the issue before you block it";
const ASKED = "The order page must say **when the parcel arrives**.";

const ANSWERS = `
if (prompt.includes("You are the planner")) {
  result = { risk: "L2", maxParallel: 1, summary: "Show the delivery date", steps: [{ key: "page", title: "Show the date", repository: "${REPOSITORY}", role: "implementer", scope: ["**"], dependsOn: [], capabilities: [] }] };
} else if (prompt.includes("You are the reviewer")) {
  result = { verdict: "approve", summary: "Fine.", findings: [] };
} else {
  fs.writeFileSync("page.txt", "date\\n");
  result = { summary: "The page shows the date.", docs: [], openQuestions: [], docsNotApplicable: "internal" };
}`;

let dir = "";
let github: FakeGitHub;
let youtrack: FakeYouTrack;
let panel: EmptyPanel;
let machine: Machine;

test.beforeEach(async () => {
  dir = mkdtempSync(path.join(tmpdir(), "kindevai-youtrack-"));
  mkdirSync(path.join(dir, "youtrack"));
  youtrack = new FakeYouTrack(path.join(dir, "youtrack"), {
    Project: "SHOP",
    States: [{ Name: "Open" }, { Name: "In Progress" }, { Name: "Blocked" }, { Name: "Done", Resolved: true }],
    Refuse: { Blocked: RULE },
    Issues: [
      { ID: "SHOP-7", Summary: "Show the delivery date", Description: ASKED, State: "Open", Priority: "Major", Assignee: { Login: "anna", Name: "Anna K" }, Tags: ["checkout"],
        Comments: [{ Author: { Login: "anna", Name: "Anna K" }, Text: "Customers ask for it every day.", Created: Date.now() }] },
      { ID: "SHOP-8", Summary: "Nobody asked for this yet", State: "Open" },
      { ID: "SHOP-9", Summary: "Salaries", State: "Open", Limited: true },
    ],
  });
  await youtrack.start();
  github = new FakeGitHub(path.join(dir, "github"), [{ name: REPOSITORY }]);
  github.installed = true;
  github.createBranch("dev", REPOSITORY);
  github.ci = () => "success";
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
  await youtrack?.stop();
  rmSync(dir, { recursive: true, force: true });
});

interface Detail {
  task: { id: string; state: string; youtrackIssue?: string };
  pullRequests: { number?: number; merge?: string }[];
}

test("an issue of YouTrack from the board to the merge and back", async ({ page }) => {
  await confirmStepUps(page, PASSWORD); // KIN-442: the panel asks for a step-up before guarded actions
  test.setTimeout(300_000);
  const t = words("en");
  const call = async <T>(method: string, at: string, data?: unknown): Promise<T> => {
    const res = await fetchConfirmed(page.request, panel.url, at, { method, data }, PASSWORD); // KIN-441 guards
    expect(res.ok(), `${method} ${at}: ${res.status()} ${await res.text()}`).toBe(true);
    return (res.status() === 204 ? undefined : await res.json()) as T;
  };
  const until = <T>(what: string, read: () => Promise<T>, ok: (v: T) => boolean) => {
    let last: T;
    return expect.poll(async () => ok((last = await read())), { message: what, timeout: 120_000, intervals: [500] }).toBe(true).then(() => last);
  };

  // A panel with GitHub and YouTrack, the project, and a machine with Claude Code but no Codex.
  await call("POST", "/api/setup", { token: panel.setupToken(), login: "maria", password: PASSWORD, platformName: "Acme" });
  await call("POST", "/api/auth/login", { login: "maria", password: PASSWORD });
  await call("PUT", "/api/integrations/github", { appId: "4242", privateKey: github.appKey, webhookSecret: "flow-webhook-secret-0123456789" });
  await call("PUT", "/api/integrations/youtrack", { baseUrl: youtrack.url, token: youtrack.token });
  const { id: project } = await call<{ id: string }>("POST", "/api/projects", { name: "Shop", slug: "shop" });
  await call("POST", `/api/projects/${project}/repositories`, { owner: "acme", name: "online-shop" });
  type Integrations = { repositories: { github: { sync: { status: string } } }[] };
  await until("the repository is read from GitHub", () => call<Integrations>("GET", `/api/projects/${project}/integrations`), (p) => p.repositories[0]?.github.sync.status === "ok");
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
  await until("the runner says what it can do", () => call<{ runners: { supported: boolean }[] }>("GET", `/api/projects/${project}/read-access`), (a) => !!a.runners[0]?.supported);
  await call("PUT", `/api/network/runner-checks/${runner!.id}`, { mode: "check", ipv4: MACHINE_IP });

  // The Owner links the project and reads who will see the issues before choosing it.
  await page.goto(`${panel.url}/projects/${project}/tracker`);
  await page.getByRole("button", { name: t("integrations.youtrackOfferChoose") }).click();
  const link = page.getByRole("dialog");
  await expect(link.getByText(t("integrations.boardAccessHint"))).toBeVisible();
  await link.getByRole("radio", { name: "SHOP" }).check();
  await link.getByRole("button", { name: t("integrations.saveYoutrackProject") }).click();
  await expect(link).toBeHidden();
  await call("PUT", `/api/projects/${project}/integrations/youtrack/states`, { states: { RUNNING: "In Progress", COMPLETED: "Done" } });

  // The board has YouTrack's columns. A move that a workflow rule forbids comes back with the rule.
  await page.goto(`${panel.url}/projects/${project}/board`);
  const column = (name: string) => page.getByRole("region", { name, exact: true });
  await expect(column("Open").getByRole("link", { name: "Show the delivery date" })).toBeVisible({ timeout: 30_000 });
  await expect(column("Open").getByText(t("youtrackIssues.restricted"))).toBeVisible(); // SHOP-9, for the Owner alone
  const move = async (issue: string, to: string) => {
    await page.getByRole("button", { name: t("board.moveMenu", { key: issue }) }).click();
    await page.getByRole("menuitem", { name: t("board.moveToColumn", { column: to }) }).click();
  };
  await move("SHOP-8", "Blocked");
  await expect(column("Open").getByText(t("youtrackIssues.refused_rule", { column: "Blocked" }))).toBeVisible({ timeout: 30_000 });
  await column("Open").getByText(t("ui.technicalDetails")).click(); // YouTrack's own words are folded under it (KIN-641)
  await expect(column("Open").getByText(RULE)).toBeVisible();
  await move("SHOP-8", "In Progress");
  await expect.poll(async () => (await youtrack.issue("SHOP-8")).State, { timeout: 30_000 }).toBe("In Progress");
  await expect(column("In Progress").getByRole("link", { name: "Nobody asked for this yet" })).toBeVisible();

  // The issue's page, then the agent: Codex is not on the machine and says so.
  await column("Open").getByRole("link", { name: "Show the delivery date" }).click();
  await expect(page.getByText("when the parcel arrives")).toBeVisible({ timeout: 30_000 });
  await expect(page.getByText("Customers ask for it every day.")).toBeVisible();
  await page.getByRole("button", { name: t("youtrackIssues.run_run") }).click();
  const form = page.getByRole("dialog");
  await expect(form.getByRole("radio", { name: "Codex" })).toBeDisabled();
  await expect(form.getByText(t("youtrackIssues.tool_not_installed"))).toBeVisible();
  await form.getByRole("radio", { name: "Claude Code" }).check();
  await form.getByRole("button", { name: t("youtrackIssues.run_run") }).click();
  await expect(form).toBeHidden();
  type IssueNow = { issue: { state: string; task?: { id: string; state: string } } };
  const issue = () => call<IssueNow>("GET", `/api/projects/${project}/youtrack/issues/SHOP-7`);
  const started = await until("the task is started", issue, (i) => !!i.issue.task);
  const task = started.issue.task!.id;
  const detail = () => call<Detail>("GET", `/api/tasks/${task}`);
  const approvals = () => call<{ scope: string; state: string }[]>("GET", `/api/approvals?taskId=${task}`);

  // The L2 plan runs without a word from the Owner; the merge into dev waits for one, and the open page says so.
  await until("the pull request is open", detail, (d) => !!d.pullRequests[0]?.number);
  expect(machine.prompts()[0]).toContain(ASKED); // the planner has YouTrack's text
  await expect.poll(async () => (await youtrack.issue("SHOP-7")).State, { timeout: 60_000 }).toBe("In Progress");
  await expect(page.getByText(t("blockers.kind_approval_merge"), { exact: true })).toBeVisible({ timeout: 120_000 });
  expect((await approvals()).map((a) => [a.scope, a.state])).toEqual([["integrate_dev", "pending"]]);
  expect(github.merges).toEqual([]);

  const approve = async (subject: string) => {
    await page.goto(`${panel.url}/approvals`);
    await page.getByRole("link", { name: new RegExp(`\\(${subject}:`) }).click();
    const button = page.getByRole("button", { name: t("approvals.approve", { number: 1 }) });
    await button.waitFor();
    await page.waitForTimeout(700); // a press as the button appears is ignored on purpose (KIN-277)
    await button.click();
    await expect(notice(page, t("approvals.approved"))).toBeVisible();
  };

  // The card leads to the pull request; the merge is approved and YouTrack hears of all of it.
  await page.goto(`${panel.url}/projects/${project}/youtrack/SHOP-7`);
  await expect(page.getByRole("link", { name: new RegExp(REPOSITORY) })).toBeVisible();
  await approve(t("approvals.scope_integrate_dev"));
  await until("the task is completed", detail, (d) => d.task.state === "COMPLETED");
  expect(github.merges).toEqual([`${REPOSITORY}#1`]);
  expect(github.read("dev", "page.txt", REPOSITORY)).toBe("date\n");
  await expect.poll(async () => (await youtrack.issue("SHOP-7")).State, { timeout: 60_000 }).toBe("Done");
  const done = await youtrack.issue("SHOP-7");
  const said = done.Comments!.map((c) => c.Text).join("\n");
  expect(said).toContain("**Task COMPLETED**"); // KIN-438: the comment carries no brand
  expect(said).toContain(`https://github.com/${REPOSITORY}/pull/1`);
  expect(done.Tags).toEqual(["checkout"]); // no trigger tag was ever needed
  await page.goto(`${panel.url}/projects/${project}/board`);
  await page.getByRole("button", { name: t("youtrackIssues.refresh") }).click();
  await expect(column("Done").getByRole("link", { name: "Show the delivery date" })).toBeVisible({ timeout: 60_000 });
  const { tasks } = await call<{ tasks: unknown[] }>("GET", "/api/tasks");
  expect(tasks).toHaveLength(1);
  expect(github.writes.filter((w) => /\bmain\b|\bmaster\b/.test(w))).toEqual([]);
});

function words(lang: "en" | "ru") {
  const text = translate(lang);
  return (key: string, values: Record<string, string | number> = {}) => text(key).replace(/\{\{(\w+)\}\}/g, (_, name: string) => String(values[name]));
}
