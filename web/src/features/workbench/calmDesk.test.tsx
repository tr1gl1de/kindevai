// KIN-684 (docs/design/calm-ui.md): the task page is a title, one meta line, one block of what happens now with one main
// button; the rest is below it, quieter and folded. KIN-639: its rules come with its own sheet at every width.
import { readdirSync, readFileSync } from "node:fs";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, describe, expect, it } from "vitest";
import type { Step, TaskDetail } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";
import { stubViewport } from "../../test/viewport";

const at = "2026-12-15T10:00:00Z";
const step = (id: string, over: Partial<Step> = {}): Step => ({
  id, key: id, title: `Step ${id}`, repository: "acme/api", dependsOn: [], state: "SUCCEEDED", fence: 1,
  agentTime: { ms: 1000, status: "complete" }, report: `Report of ${id}.`,
  attempts: [{ number: 1, runnerId: "r1", fence: 1, state: "SUCCEEDED", startedAt: at, finishedAt: at, workStartedAt: at, workEndedAt: at, workMs: 1000, workStatus: "complete" }],
  review: { phase: "publish", round: 0, maxRounds: 2,
    handoff: { attempt: 1, summary: "", docs: [], openQuestions: [], files: ["bill.go"], filesTotal: 1, testStatus: "passed", tests: null },
    verdict: { attempt: 1, round: 0, verdict: "approve", summary: "", findings: [] } },
  ...over,
}) as Step;
const task = (state: TaskDetail["task"]["state"], steps: Step[] = [step("s1")], more: Partial<TaskDetail> = {}, about: Partial<TaskDetail["task"]> = {}): TaskDetail => ({
  task: { id: "t1", projectId: "p1", title: "Add billing", state, youtrackIssue: "KIN-7", planRevision: 1, createdAt: at, updatedAt: at, ...about },
  revision: { number: 1, hash: "2".repeat(64), risk: "L1", summary: "Billing tables and API", maxParallel: 1, contracts: [], migrations: [], tests: [], docs: [],
    repositories: [], createdBy: "planner", createdAt: at, steps: [] },
  planning: null, canManage: true, canWork: true, canMergeWithoutCI: false, startedBy: "ivan",
  execution: { id: "e1", planRevision: 1, planHash: "2".repeat(64), state: "SUCCEEDED", createdAt: at, finishedAt: null, steps, agentTime: { ms: 1000, status: "complete" } },
  pullRequests: [{ repository: "acme/api", branch: "feature/t1--s1", headSha: "h", state: "open", number: 7, url: "https://github.com/acme/api/pull/7", current: true, ci: "passed", updatedAt: at }],
  time: { agentMs: 90_000, agentStatus: "incomplete", calendarMs: 0, running: false, started: true },
  ...more,
}) as TaskDetail;

function serve(d: TaskDetail) {
  sessionStorage.setItem("kindevai.shell", "ide");
  const project = { id: "p1", slug: "alpha", name: "Alpha", myRole: "owner", createdAt: at };
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/tasks/t1", () => json(d)),
    http.get("/api/approvals", () => json([])),
    http.get("/api/tasks/t1/notes", () => json({ notes: [], canWrite: true, maxMessageChars: 1000 })),
    http.get("/api/projects/p1", () => json({ ...project, members: [] })),
    http.get("/api/tasks/t1/tracker-actions", () => json({ actions: [] })),
    http.get("/api/tasks/t1/chat", () => json({ messages: [], active: null, wait: null, canAsk: true, maxMessageChars: 4000 })),
    http.get("/api/projects", () => json([project])),
  );
}
const open = async (path = "/tasks/t1") => {
  const r = await renderApp(path);
  await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 });
  const main = screen.getByRole("main");
  await within(main).findByRole("tablist", {}, { timeout: 15_000 });
  return { ...r, main, header: within(main).getByRole("heading", { level: 1 }).closest("header") as HTMLElement };
};
const tinted = (el: Element) => el.querySelectorAll(".badge.tone-warning, .badge.tone-danger");

let restore = () => {};
afterEach(() => {
  restore();
  localStorage.clear();
});

describe("criterion 1: the header is the title and one meta line", () => {
  it("has one state and at most three facts in words, no plates, who started it is under About", async () => {
    restore = stubViewport(1440);
    serve(task("COMPLETED"));
    const { header, main } = await open();
    const facts = within(header).getByRole("list", { name: "Task facts" });
    const items = within(facts).getAllByRole("listitem");
    expect(items).toHaveLength(4); // the state and three facts
    expect(items[0]).toHaveTextContent("Done");
    expect(facts.querySelectorAll(".badge")).toHaveLength(1);
    expect(facts.querySelector("code")).toBeNull();
    expect(within(facts).getByRole("link", { name: "Alpha" })).toBeInTheDocument();
    expect(within(facts).getByText("KIN-7")).toBeInTheDocument();
    expect(items[3]).toHaveTextContent(/1 min 30 sec.*incomplete/i); // never a plain total, and no second badge
    expect(within(header).queryByText("ivan")).toBeNull();
    await userEvent.click(within(main).getByRole("tab", { name: "About the task" }));
    expect(await within(main).findByText("ivan")).toBeInTheDocument();
  });

  it("a paused task has one badge, that it is paused", async () => {
    restore = stubViewport(1440);
    serve(task("RUNNING", [step("s1", { state: "RUNNING" })], {}, { paused: true }));
    const { header } = await open();
    const facts = within(header).getByRole("list", { name: "Task facts" });
    expect(facts.querySelectorAll(".badge")).toHaveLength(1);
    expect(within(facts).getByText("Paused")).toBeInTheDocument();
  });

  it("a paused task that failed keeps both words, with one tint", async () => {
    restore = stubViewport(1440);
    serve(task("FAILED", [step("s1", { state: "FAILED" })], {}, { paused: true }));
    const { header } = await open();
    const facts = within(header).getByRole("list", { name: "Task facts" });
    expect(within(facts).getByText("Failed")).toBeInTheDocument();
    expect(within(facts).getByText("Paused")).toBeInTheDocument();
    expect(tinted(facts)).toHaveLength(1);
  });
});

describe("criterion 2: one block of now, the rest folded and quieter", () => {
  it("folds the plan and the checks; the last step says its report, the earlier ones a line", async () => {
    restore = stubViewport(1440);
    serve(task("COMPLETED", [step("s1"), step("s2", { dependsOn: ["s1"] })]));
    const { main, container } = await open();
    const feed = await within(main).findByRole("region", { name: "Steps" });
    const fold = (el: HTMLElement) => el.closest("details");
    expect(fold(within(feed).getByText("Billing tables and API"))).not.toHaveAttribute("open");
    expect(fold(within(feed).getByText("Report of s1."))).not.toHaveAttribute("open");
    expect(fold(within(feed).getByText("Report of s2."))).toBeNull();
    for (const x of within(feed).getAllByText("Passed")) expect(fold(x)).not.toHaveAttribute("open");
    // Shut, the row still says how the checks went.
    for (const row of feed.querySelectorAll(".feed-how > summary")) expect(row).toHaveTextContent("Tests: Passed, Approved");
    await expectAccessible(container);
  });

  it("keeps the summary of a new plan in view: its steps have not run, whatever ran before", async () => {
    restore = stubViewport(1440);
    const d = task("AWAITING_APPROVAL", [step("s1")], { canManage: false }, { planRevision: 2 });
    serve({ ...d, revision: { ...d.revision!, number: 2, summary: "Billing in two parts" } });
    const { main } = await open();
    const feed = await within(main).findByRole("region", { name: "Steps" });
    expect(within(feed).getByText("Billing in two parts").closest("details")).toBeNull();
  });

  it.each([
    ["failed tests", { review: { ...step("x").review!, handoff: { ...step("x").review!.handoff!, testStatus: "failed" } } }, "Failed"],
    ["changes requested", { review: { ...step("x").review!, verdict: { ...step("x").review!.verdict!, verdict: "changes_requested" } } }, "Changes requested"],
  ] as const)("never folds away %s", async (_, over, words) => {
    restore = stubViewport(1440);
    serve(task("COMPLETED", [step("s1", over as Partial<Step>), step("s2", { dependsOn: ["s1"] })]));
    const { main } = await open();
    const feed = await within(main).findByRole("region", { name: "Steps" });
    expect(within(feed).getByText(words, { selector: ".badge" }).closest("details")).toBeNull();
    expect(within(feed).getByText("Report of s1.").closest("details")).toBeNull();
  });

  it("a link to a step opens it", async () => {
    restore = stubViewport(1440);
    serve(task("COMPLETED", [step("s1"), step("s2", { dependsOn: ["s1"] })]));
    const { main } = await open("/tasks/t1#step-s1");
    const feed = await within(main).findByRole("region", { name: "Steps" });
    expect(within(feed).getByText("Report of s1.").closest("details")).toHaveAttribute("open");
  });

  it("on a phone the ways to the chats are one quiet row of links, the task's own first", async () => {
    restore = stubViewport(390);
    serve(task("RUNNING", [step("s1", { state: "RUNNING" })]));
    const { header } = await open();
    const chat = within(header).getByRole("link", { name: "Task chat" });
    expect(chat).not.toHaveClass("button");
    const nav = within(header).getByRole("navigation", { name: "Chats" });
    expect(within(nav).getAllByRole("link")[0]).toBe(chat);
  });
});

describe("criterion 3 (KIN-639): the desk's rules load with the desk", () => {
  const css = (file: string) => readFileSync(file, "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
  it("declares no rule of the desk in workbench.css only", () => {
    const frame = css("src/features/workbench/workbench.css");
    const own = css("src/features/workbench/taskDesk.css");
    const desk = readFileSync("src/features/workbench/TaskDesk.tsx", "utf8");
    expect(desk).toContain('import "./taskDesk.css";');
    // Whatever class of the workbench the desk draws is not styled by the frame's sheet, which phones never load.
    const used = [...new Set([...desk.matchAll(/className="([^"]*)"/g)].flatMap((m) => m[1]!.split(" ")).filter((c) => c.startsWith("wb-")))];
    expect(used).toEqual(expect.arrayContaining(["wb-desk", "wb-decision", "wb-plan-summary"]));
    expect(used.filter((c) => new RegExp(`\\.${c}(?![\\w-])`).test(frame))).toEqual([]);
    for (const c of ["wb-desk", "wb-decision", "wb-plan-summary"]) expect(own).toMatch(new RegExp(`\\.${c}(?![\\w-])`));
    expect(own).toMatch(/\.wb-desk \{[^}]*gap: var\(--gap-section\)/);
    expect(own).not.toContain("@media"); // at every width
  });

  it("loads the frame's sheet from the frame alone", () => {
    const users = readdirSync("src/features/workbench").filter((f) => f.endsWith(".tsx") && !f.includes(".test."))
      .filter((f) => readFileSync(`src/features/workbench/${f}`, "utf8").includes('"./workbench.css"'));
    expect(users).not.toContain("TaskDesk.tsx");
  });

  // KIN-686: the room under a step parts it from the next one; under the last it was a second page end.
  it("leaves no room for a next step under the last one", () => {
    expect(css("src/features/tasks/stepFeed.css")).toMatch(/\.feed-step:last-child > \.feed-body \{\s*padding-bottom: 0;/);
  });
});
