// KIN-575 with KIN-569: the start link of a question notice (work_<task>) opens a page that shows the question.
import { screen, within } from "@testing-library/react";
import { http } from "msw";
import { afterEach, describe, expect, it } from "vitest";
import type { AgentDecision, Me, TaskDetail } from "../../api/types";
import { apiError, json, server } from "../../test/msw";
import { renderApp } from "../../test/render";
import { stubViewport } from "../../test/viewport";

const alice: Me = { id: "u2", login: "alice", role: "user", mustChangePassword: false };
const at = "2026-12-15T10:00:00Z";
const task = (state: TaskDetail["task"]["state"]): TaskDetail => ({
  task: { id: "t1", projectId: "p1", title: "Add billing", state, planRevision: 0, createdAt: at, updatedAt: at },
  revision: null, planning: null, canManage: false, canMergeWithoutCI: false, execution: null, pullRequests: [],
  time: { agentMs: 0, agentStatus: "complete", calendarMs: 0, running: false, started: false },
}) as unknown as TaskDetail;

const question = (over: Partial<AgentDecision>): AgentDecision => ({
  id: "d1", stepId: "s1", stepKey: "api", fence: 1, kind: "choice", question: "Which store?",
  options: [{ id: "sqlite", label: "SQLite" }, { id: "files", label: "Files" }], recommended: "sqlite", state: "open",
  createdAt: "2026-12-15T10:05:00Z", expiresAt: "2026-12-18T10:05:00Z", ...over,
});

describe("a question notice's start link (KIN-575)", () => {
  let restore = () => {};
  afterEach(() => {
    restore();
    localStorage.clear();
    sessionStorage.clear();
  });

  it.each([
    ["the agent's question of a step", task("RUNNING"), question({})],
    ["the planner's question, sent with an answer in the plan chat", task("READY"), question({ stepId: "planner_run1", stepKey: "planner" })],
  ])("shows %s as a decision card on a phone, in the Mini App and the default shell", async (_, detail, asked) => {
    sessionStorage.setItem("kindevai.shell", "ide"); // test/setup.ts picks the classic page otherwise
    restore = stubViewport(390);
    let signedIn = false;
    server.use(
      http.get("/api/auth/me", () => (signedIn ? json(alice) : apiError(401, "unauthenticated"))),
      http.post("/api/telegram/login", () => {
        signedIn = true;
        return json({ user: alice });
      }),
      http.get("/api/tasks/t1", () => json(detail)),
      http.get("/api/tasks/t1/decisions", () => json({ canAnswer: true, decisions: [asked] })),
      http.get("/api/projects", () => json([{ id: "p1", slug: "alpha", name: "Alpha", myRole: "developer", createdAt: at }])),
      http.get("/api/tasks/t1/tracker-actions", () => json({ actions: [] })),
    );
    await renderApp("/", "en", { initData: "x", startParam: "work_t1", languageCode: "en" });
    const card = await screen.findByRole("region", { name: "The agent asks you to choose" }, { timeout: 15_000 });
    expect(within(card).getByText("Which store?")).toBeInTheDocument();
    for (const option of [/^SQLite/, /^Files/]) expect(within(card).getByRole("button", { name: option })).toBeInTheDocument();
  });
});
