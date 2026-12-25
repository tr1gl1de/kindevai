// KIN-657: what the chat over all projects adds: project markers, one choice among candidates, the server's codes in
// words, what a run left out, and who is offered the chat on "/".
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, describe, expect, it } from "vitest";
import type { Blocker, OrchestratorAction } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";
import { stubViewport } from "../../test/viewport";

const old = "2026-12-16T10:00:00Z";
const message = { id: "m2", cursor: 2, role: "assistant", text: "Here.", createdAt: old };
const projects = [
  { id: "p1", name: "Shop", myRole: "owner", state: "active" },
  { id: "p2", name: "Blog", myRole: "project_admin", state: "active" },
];
const act = (id: string, over: Partial<OrchestratorAction> = {}): OrchestratorAction => ({
  id, cursor: Number(id.slice(1)), type: "start_task", status: "pending_confirmation", payloadHash: `h-${id}`, payload: "{}",
  messageId: "m2", createdAt: old, projectId: "p1", tasks: [], ...over,
}) as OrchestratorAction;

function serve({ actions = [] as OrchestratorAction[], messages = [message] as unknown[], live = {} as object, list = projects as unknown[], blockers = [] as Blocker[] } = {}) {
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json(list)),
    http.get("/api/orchestrator/messages", () => json({ nextBefore: 0, messages })),
    http.get("/api/orchestrator/actions", () => json({ nextBefore: 0, actions })),
    http.get("/api/orchestrator/live", () => json({ running: false, toolsNext: 0, ...live })),
    http.get("/api/blockers", () => json({ generatedAt: old, blockers, summary: { total: blockers.length, mine: 0, byKind: {}, byWho: {} }, truncated: false })),
  );
}

let restore = () => {};
afterEach(() => {
  restore();
  localStorage.clear();
  sessionStorage.clear();
});

const phone = () => {
  restore = stubViewport(390);
};
const chat = () => screen.findByRole("region", { name: "Main chat" }, { timeout: 15_000 });

describe("the start page", () => {
  it("opens with the chat on a phone, has the Overview one tap away; the Chat tab leads back to it", async () => {
    phone();
    serve();
    const { container } = await renderApp("/");
    await chat();
    const user = userEvent.setup();
    await expectAccessible(container);
    await user.click(screen.getByRole("radio", { name: "Overview" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Overview" })).toBeInTheDocument();
    await user.click(within(screen.getByRole("navigation", { name: "Main" })).getByRole("link", { name: "Tasks" }));
    await user.click(within(screen.getByRole("navigation", { name: "Main" })).getByRole("link", { name: "Chat" }));
    expect(await screen.findByRole("radio", { name: "Chat" })).toBeChecked();
  });

  it("is the usual Overview for who manages no project", async () => {
    phone();
    serve({ list: [{ id: "p1", name: "Shop", myRole: "member", state: "active" }] });
    await renderApp("/");
    expect(await screen.findByRole("heading", { level: 1, name: "Overview" }, { timeout: 15_000 })).toBeInTheDocument();
    expect(screen.queryByRole("radio", { name: "Chat" })).toBeNull();
    expect(screen.queryByRole("region", { name: "Main chat" })).toBeNull();
  });

  it("puts the main chat in the right panel on a computer, the Overview in the centre", async () => {
    restore = stubViewport(1440);
    sessionStorage.setItem("kindevai.shell", "ide");
    serve();
    await renderApp("/");
    const region = await chat();
    expect(screen.getByRole("complementary", { name: "Task panel" })).toContainElement(region);
    expect(await screen.findByRole("heading", { level: 1, name: "Overview" })).toBeInTheDocument();
    expect(screen.queryByRole("radio", { name: "Chat" })).toBeNull();
  });
});

describe("the chat over all projects", () => {
  it("offers lines to tap while it is empty", async () => {
    phone();
    serve({ messages: [] });
    await renderApp("/");
    const region = await chat();
    const user = userEvent.setup();
    expect(await within(region).findByRole("button", { name: /waits for me/i })).toBeInTheDocument();
    await user.click(within(region).getByRole("button", { name: /Create a task/ }));
    expect(within(region).getByRole("textbox")).toHaveValue("Create a task in Shop: ");
  });

  it("shows several candidates as one choice, each with its project", async () => {
    phone();
    const confirmed: string[] = [];
    serve({ actions: [
      act("a1", { payload: '{"choice":true}', issue: { key: "DAB-85", title: "Login" } }),
      act("a2", { payload: '{"choice":true}', projectId: "p2", issue: { key: "BL-85", title: "Feed" } }),
    ] });
    server.use(http.post("/api/orchestrator/actions/:id/confirm", ({ params }) => {
      confirmed.push(String(params.id));
      return json(act("a2", { status: "applied", payload: '{"choice":true}', projectId: "p2" }));
    }));
    await renderApp("/");
    const group = await within(await chat()).findByRole("group", { name: "Which one do you mean?" });
    expect(within(group).getByRole("link", { name: "Shop" })).toHaveAttribute("href", "/projects/p1/chat");
    expect(within(group).getByRole("link", { name: "Blog" })).toBeInTheDocument();
    await userEvent.setup().click(within(group).getByRole("button", { name: "This one: Blog BL-85" }));
    await waitFor(() => expect(confirmed).toEqual(["a2"]));
  });

  it("shows only the chosen one of a decided choice", async () => {
    phone();
    serve({ actions: [
      act("a1", { status: "dismissed", payload: '{"choice":true}', issue: { key: "DAB-85" } }),
      act("a2", { status: "applied", payload: '{"choice":true}', projectId: "p2", issue: { key: "BL-85" } }),
    ] });
    await renderApp("/");
    const region = await chat();
    expect(await within(region).findByText("BL-85")).toBeInTheDocument();
    expect(within(region).queryByText("DAB-85")).toBeNull();
  });

  it("says a new issue is being created and that it will be started", async () => {
    phone();
    serve({ actions: [act("a1", { type: "create_issue", status: "accepted", payload: '{"type":"create_issue","title":"T","start":true}', proposal: { title: "Export" }, issue: { key: "…" } })] });
    await renderApp("/");
    const region = await chat();
    expect(await within(region).findByText("Being created in the tracker")).toBeInTheDocument();
    expect(within(region).getByText("The agent will start on it once it is created.")).toBeInTheDocument();
    expect(within(region).queryByText("…")).toBeNull();
  });

  it("confirms a create with a start under a button that says both", async () => {
    phone();
    serve({ actions: [act("a1", { type: "create_issue", payload: '{"start":true}', proposal: { title: "Export" } })] });
    await renderApp("/");
    expect(await within(await chat()).findByRole("button", { name: "Create and start" })).toBeInTheDocument();
  });

  it("puts the server's refusal codes into words and folds the unknown ones", async () => {
    phone();
    serve({ actions: [
      act("a1", { type: "set_stage", status: "failed", reason: "execute_failed", result: "stage: closes_task", issue: { key: "DAB-1" }, proposal: { stage: "Done" } }),
      act("a2", { status: "failed", reason: "execute_failed", result: "weird internal thing" }),
      act("a3", { status: "rejected", reason: "other_project", projectId: "", type: "comment_issue" }),
      act("a4", { status: "rejected", reason: "not_covered" }),
    ] });
    await renderApp("/");
    const region = await chat();
    expect(await within(region).findByText(/That state closes the task/)).toBeInTheDocument();
    expect(within(region).queryByText(/closes_task/)).toBeNull();
    expect(within(region).getAllByText(/try again/i)).toHaveLength(1); // only the line nobody can explain
    expect(within(region).getByText("Technical details")).toBeInTheDocument();
    expect(within(region).getByText(/outside the projects you manage/)).toBeInTheDocument();
    expect(within(region).getByText(/no machine may answer about this project/i)).toBeInTheDocument();
  });

  it("says a withheld answer in words", async () => {
    phone();
    serve({ messages: [{ ...message, code: "withheld", text: "server english" }] });
    await renderApp("/");
    expect(await within(await chat()).findByText("Hidden: it was about a project you no longer manage.")).toBeInTheDocument();
  });

  it.each([["no_runner", "Waiting for a machine", /give it access to the projects/], ["no_agent", "Waiting for an AI program", /Sign in to the AI program/]] as const)(
    "says calmly that the answer waits (%s) and will come by itself", async (reason, head, todo) => {
      phone();
      serve({ messages: [{ ...message, code: "run_failed", text: "server english", params: { reason, retrying: true } }] });
      await renderApp("/");
      const region = await chat();
      expect(await within(region).findByText(head)).toBeInTheDocument();
      expect(within(region).getByText(todo)).toHaveTextContent("The answer will come by itself");
      expect(within(region).queryByText(/could not answer|not given/i)).toBeNull();
    });

  it("names the projects a run left out and why, calmly above the field", async () => {
    phone();
    serve({ live: { runId: "r1", state: "answered", uncovered: [{ projectId: "p2", name: "Blog", reason: "no_runner" }] } });
    await renderApp("/");
    const note = await within(await chat()).findByTestId("chat-uncovered");
    expect(note).toHaveTextContent("Not in this answer: Blog");
    expect(note).toHaveTextContent("no machine is online");
    expect(within(note).getByRole("link", { name: "Machines" })).toHaveAttribute("href", "/machines");
  });

  it("lists only what waits in projects the person manages, each with its project", async () => {
    phone();
    const blocker = (over: Partial<Blocker>): Blocker => ({
      id: "b1", kind: "approval_merge", projectId: "p1", projectName: "Shop", title: "Login", taskId: "t1", taskState: "BLOCKED", since: old,
      who: {} as Blocker["who"], action: {} as Blocker["action"], where: { href: "/tasks/t1" }, impact: 1, actionable: true, mine: true, ...over,
    });
    serve({ blockers: [blocker({}), blocker({ id: "b9", projectId: "p9", projectName: "Other", title: "Elsewhere", taskId: "t9" })] });
    await renderApp("/");
    const region = await chat();
    expect(await within(region).findByRole("link", { name: "Shop" })).toBeInTheDocument();
    expect(within(region).queryByText("Elsewhere")).toBeNull();
  });
});
