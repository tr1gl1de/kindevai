import { expect, test, type APIRequestContext } from "@playwright/test";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { EmptyPanel, FakeGitHub, MACHINE_IP, Machine } from "./support/firstRun";
import { fetchConfirmed, confirmStepUps } from "./support/stepUp";

// KIN-384: a member starts the agent in a project that otherwise works alone. By default the Owner decides twice, before work
// begins and before the merge; with the Owner's separate permit the same task goes to dev unasked. Panel and runner are the
// real binaries; GitHub and Claude Code are fakes.
test.use({ actionTimeout: 20_000 });

const PASSWORD = "four random words here";
const ANSWERS = `
if (prompt.includes("You are the planner")) {
  result = { risk: "L0", maxParallel: 1, summary: "Add a line", steps: [{ key: "readme", title: "Add the line", repository: "acme/shop", role: "implementer", scope: ["README.md"], dependsOn: [], capabilities: [] }] };
} else if (prompt.includes("You are the reviewer")) {
  result = { verdict: "approve", summary: "Fine.", findings: [] };
} else {
  fs.appendFileSync("README.md", "\\nOne more line.\\n");
  result = { summary: "Added the line.", docs: [], openQuestions: [], docsNotApplicable: "internal" };
}`;

let dir = "";
let github: FakeGitHub;
let panel: EmptyPanel;
let machine: Machine;

test.beforeEach(async () => {
  dir = mkdtempSync(path.join(tmpdir(), "kindevai-members-"));
  github = new FakeGitHub(path.join(dir, "github"), [{ name: "acme/shop", description: "The shop" }]);
  github.installed = true;
  github.createBranch("dev", "acme/shop");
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
  canWork: boolean;
  startedBy?: string;
}
interface Approval {
  id: string;
  scope: string;
  planRevision: number;
  planHash: string;
  startedByMember?: string;
}

test("a member starts, the Owner decides; with the Owner's permit nobody is asked", async ({ page, browser }) => {
  await confirmStepUps(page, PASSWORD); // KIN-442: the panel asks for a step-up before guarded actions
  test.setTimeout(420_000);
  const as = (request: APIRequestContext) => async <T>(method: string, at: string, data?: unknown, status?: number): Promise<T> => {
    const res = await fetchConfirmed(request, panel.url, at, { method, data }, PASSWORD);
    if (status) expect(res.status(), `${method} ${at}: ${await res.text()}`).toBe(status);
    else expect(res.ok(), `${method} ${at}: ${res.status()} ${await res.text()}`).toBe(true);
    return (res.status() === 204 ? undefined : await res.json()) as T;
  };
  const until = <T>(what: string, read: () => Promise<T>, ok: (v: T) => boolean) => {
    let last: T;
    return expect.poll(async () => ok((last = await read())), { message: what, timeout: 150_000, intervals: [500] }).toBe(true).then(() => last);
  };
  const owner = as(page.request);

  await owner("POST", "/api/setup", { token: panel.setupToken(), login: "maria", password: PASSWORD, platformName: "Acme" });
  await owner("POST", "/api/auth/login", { login: "maria", password: PASSWORD });
  await owner("PUT", "/api/integrations/github", { appId: "4242", privateKey: github.appKey, webhookSecret: "flow-webhook-secret-0123456789" });
  const { id: project } = await owner<{ id: string }>("POST", "/api/projects", { name: "Shop", slug: "shop" });
  await owner("POST", `/api/projects/${project}/repositories/batch`, { repositories: [{ owner: "acme", name: "shop" }] });
  type Registered = { id: string; github: { sync: { status: string } } };
  const { repositories } = await until("the repository is read", () => owner<{ repositories: Registered[] }>("GET", `/api/projects/${project}/integrations`), (p) => p.repositories[0]?.github.sync.status === "ok");
  await owner("PUT", `/api/projects/${project}/repositories/${repositories[0]!.id}`, { integrationBranch: "dev", main: true });
  const { token } = await owner<{ token: string }>("POST", "/api/runners/enrollment-tokens");
  machine.install(panel.url, token);
  const [runner] = await until("the machine asks to be approved", () => owner<{ id: string }[]>("GET", "/api/runners"), (rs) => rs.length === 1);
  await owner("POST", `/api/runners/${runner!.id}/approve`, { projectIds: [project] });
  type Check = { runnerId: string; supported: boolean; routes: { observedIpv4?: string }[] };
  // The runner connects again once approved; until then the panel does not know what it supports (KIN-454:
  // wait for the reported capability instead of retrying the PUT, which would also hide any other refusal).
  await until("the machine's address is measured and the runner can check it", () => owner<Check[]>("GET", "/api/network/runner-checks"), (cs) => {
    const check = cs.find((c) => c.runnerId === runner!.id);
    return !!check?.routes.length && check.supported;
  });
  await owner("PUT", `/api/network/runner-checks/${runner!.id}`, { mode: "check", ipv4: MACHINE_IP });

  // The project works alone up to dev.
  const autonomy = async (memberTasks: boolean) => {
    const { exposures } = await owner<{ exposures: { code: string }[] }>("GET", `/api/projects/${project}/autonomy`);
    await owner("POST", "/api/auth/step-up", { method: "password", scope: `autonomy:${project}`, password: PASSWORD });
    await owner("PUT", `/api/projects/${project}/autonomy`, { project: { start: true, merge: true, requireCi: false, releasePr: false }, repositories: {}, memberTasks,
      acknowledged: exposures.map((e) => e.code) });
  };
  await autonomy(false);

  const invitation = await owner<{ token: string }>("POST", "/api/invitations", { projectId: project, role: "member", ttlHours: 1 });
  const theirs = await browser.newContext();
  const ivan = await theirs.newPage();
  const member = as(theirs.request);
  await member("POST", "/api/invitations/accept", { token: invitation.token, login: "ivan", password: PASSWORD });
  await member("POST", "/api/auth/login", { login: "ivan", password: PASSWORD });

  const start = async (title: string) => {
    const { task } = await member<Detail>("POST", "/api/tasks", { projectId: project, title, description: "Add a line to README.md." });
    await ivan.goto(`${panel.url}/tasks/${task.id}`);
    await ivan.getByRole("button", { name: "Plan with AI" }).click();
    return task.id;
  };
  const state = (id: string) => () => owner<Detail>("GET", `/api/tasks/${id}`);
  const pending = async (id: string) => (await owner<{ approvals: Approval[] } | Approval[]>("GET", `/api/approvals?taskId=${id}&state=pending`).then((r) => (Array.isArray(r) ? r : r.approvals)));
  const approve = async (id: string, scope: string) => {
    const a = (await pending(id)).find((x) => x.scope === scope)!;
    expect(a.startedByMember).toBe("ivan");
    const decision = { planRevision: a.planRevision, planHash: a.planHash, comment: "" };
    await member("POST", `/api/approvals/${a.id}/approve`, decision, 403);
    await owner("POST", `/api/approvals/${a.id}/approve`, decision);
  };
  const green = (id: string) => until(`task ${id} is checked`, state(id), (d) => d.task.state === "VERIFYING");

  await test.step("by default the Owner approves the start and the merge", async () => {
    const id = await start("Add a line");
    const d = await until("the plan waits for the Owner", state(id), (x) => x.task.state === "AWAITING_APPROVAL" || x.task.state === "FAILED" || x.task.state === "RUNNING");
    expect(d.task.state).toBe("AWAITING_APPROVAL");
    expect(d.startedBy).toBe("ivan");
    await ivan.reload();
    await expect(ivan.getByText("The member ivan started this task, so the Owner approves the start of work and the merge.")).toBeVisible();
    await expect(ivan.getByText(/Who acts: The Owner/)).toBeVisible();
    await page.goto(`${panel.url}/inbox`);
    await expect(page.getByText("Add a line").first()).toBeVisible();
    await approve(id, "execute");
    await green(id);
    await until("the pull request is open", async () => github.pulls.length, (n) => n === 1);
    github.ci = () => "success";
    await until("the merge waits for the Owner", () => pending(id), (as_) => as_.some((a) => a.scope === "integrate_dev"));
    await new Promise((done) => setTimeout(done, 65_000)); // longer than the reconciliation of CI: a green CI alone merges nothing
    expect(github.merges).toEqual([]);
    await approve(id, "integrate_dev");
    await until("it is in dev", state(id), (x) => x.task.state === "COMPLETED");
    expect(github.merges).toEqual(["acme/shop#1"]);
  });

  await test.step("with the permit the same task reaches dev unasked, and says who allowed it", async () => {
    await autonomy(true);
    const id = await start("Add another line");
    const d = await until("it is in dev", state(id), (x) => x.task.state === "COMPLETED" || x.task.state === "AWAITING_APPROVAL" || x.task.state === "FAILED");
    expect(d.task.state).toBe("COMPLETED");
    expect(github.merges).toEqual(["acme/shop#1", "acme/shop#2"]);
    const { actions } = await member<{ actions: { action: string; enabledBy: string }[] }>("GET", `/api/tasks/${id}/autonomy`);
    expect(actions.map((a) => [a.action, a.enabledBy])).toEqual([["start", "maria"], ["merge", "maria"]]);
  });
  expect(github.pulls.every((p) => p.base.ref === "dev")).toBe(true);
  await theirs.close();
});
