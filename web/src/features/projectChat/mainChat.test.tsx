// KIN-657: what the chat over all projects adds: project markers, one choice among candidates, the server's codes in
// words, what a run left out, and who is offered the chat on "/".
import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter, useLocation } from "react-router";
import { afterEach, describe, expect, it } from "vitest";
import type { Blocker, OrchestratorAction } from "../../api/types";
import { createQueryClient } from "../../app/queryClient";
import { createI18n } from "../../i18n";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";
import { stubViewport } from "../../test/viewport";
import { HomePage } from "../dashboard/HomePage";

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

  it("forgets the view a way in named once another is picked, so Back and reload keep the pick", async () => {
    phone();
    serve();
    let at = { search: "", state: null as unknown };
    function Probe() {
      at = useLocation();
      return null;
    }
    render(
      <QueryClientProvider client={createQueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <I18nextProvider i18n={await createI18n({ lng: "en" })}>
          <MemoryRouter initialEntries={[{ pathname: "/", search: "?view=chat&x=1", state: { view: "chat" } }]}>
            <HomePage me={owner} />
            <Probe />
          </MemoryRouter>
        </I18nextProvider>
      </QueryClientProvider>,
    );
    await userEvent.setup().click(await screen.findByRole("radio", { name: "Overview" }, { timeout: 15_000 }));
    expect(at.search).toBe("?x=1");
    expect(at.state).toBeNull();
    expect(screen.getByRole("radio", { name: "Overview" })).toBeChecked();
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

  const creating = (id: string, projectId: string, over: Partial<OrchestratorAction> = {}) => act(id, {
    type: "create_task", projectId, payload: '{"type":"create_task","title":"Export","choice":true}', proposal: { title: "Export", text: "As CSV" }, ...over,
  });
  /** The list as the server has it after a decision: a new read says what happened to the others. */
  const decisions = (first: OrchestratorAction[], after: (id: string, verb: string) => { done: OrchestratorAction; list: OrchestratorAction[] }) => {
    let list = first;
    const posted: string[] = [];
    serve({ actions: first });
    server.use(
      http.get("/api/orchestrator/actions", () => json({ nextBefore: 0, actions: list })),
      http.post("/api/orchestrator/actions/:id/:verb", ({ params }) => {
        posted.push(`${String(params.verb)} ${String(params.id)}`);
        const next = after(String(params.id), String(params.verb));
        list = next.list;
        return json(next.done);
      }),
    );
    return posted;
  };

  it("asks which project a new task is for, shows what will be created, and creates it there", async () => {
    phone();
    const a = creating("a1", "p1");
    const b = creating("a2", "p2");
    const applied = { ...b, status: "applied" as const, tasks: [{ id: "t1", title: "Export", state: "CREATED" as const }] };
    const posted = decisions([a, b], () => ({ done: applied, list: [{ ...a, status: "dismissed" }, applied] }));
    const { container } = await renderApp("/");
    const region = await chat();
    const group = await within(region).findByRole("group", { name: "Which project is it for?" });
    expect(within(group).getByText("Export")).toBeInTheDocument();
    expect(within(group).getByText("As CSV")).toBeInTheDocument();
    expect(within(group).getByRole("button", { name: "This one: Shop Export" })).toBeInTheDocument();
    await expectAccessible(container);
    await userEvent.setup().click(within(group).getByRole("button", { name: "This one: Blog Export" }));
    await waitFor(() => expect(posted).toEqual(["confirm a2"]));
    expect(await within(region).findByText("Confirmed.")).toBeInTheDocument();
    await waitFor(() => expect(within(region).getByRole("link", { name: "Export" }).closest("li.action-tile")).toHaveFocus());
  });

  it("keeps apart actions that say different things: each shows its own words and stage", async () => {
    phone();
    const comment = (id: string, key: string, text: string) => act(id, {
      type: "comment_issue", payload: '{"choice":true}', issue: { key }, proposal: { text },
    });
    const stage = (id: string, key: string, to: string) => act(id, {
      type: "set_stage", payload: '{"choice":true}', issue: { key }, proposal: { stage: to },
    });
    serve({ actions: [comment("a1", "DAB-1", "first words"), comment("a2", "DAB-2", "second words"), stage("a3", "DAB-3", "Review"), stage("a4", "DAB-4", "Done")] });
    await renderApp("/");
    const region = await chat();
    expect(await within(region).findByText("second words")).toBeInTheDocument();
    expect(within(region).getByText("first words")).toBeInTheDocument();
    expect(within(region).getByText("New stage: Done")).toBeInTheDocument();
    expect(within(region).getByText("New stage: Review")).toBeInTheDocument();
    expect(within(region).queryByRole("group", { name: "Which one do you mean?" })).toBeNull();
  });

  it("says in a choice that the agent will start at once, and keeps a start apart from none", async () => {
    phone();
    const starting = (id: string, projectId: string) => act(id, {
      type: "create_issue", projectId, payload: '{"choice":true,"start":true}', proposal: { title: "Export" },
    });
    serve({ actions: [starting("a1", "p1"), starting("a2", "p2")] });
    await renderApp("/");
    const group = await within(await chat()).findByRole("group", { name: "Which project is it for?" });
    expect(within(group).getByText("The agent will start on it once it is created.")).toBeInTheDocument();
  });

  it("says why a picked candidate failed, never that it was confirmed, and keeps the focus on it", async () => {
    phone();
    const a = creating("a1", "p1");
    const b = creating("a2", "p2");
    const failed = { ...b, status: "failed" as const, reason: "execute_failed" };
    decisions([a, b], () => ({ done: failed, list: [{ ...a, status: "dismissed" }, failed] }));
    await renderApp("/");
    const region = await chat();
    await userEvent.setup().click(await within(region).findByRole("button", { name: "This one: Blog Export" }));
    await waitFor(() => expect(document.activeElement).toHaveClass("status-failed"));
    await waitFor(() => expect(within(region).getAllByText(/^Why:/).filter((e) => e.closest("output"))).toHaveLength(1));
    expect(within(region).queryByText("Confirmed.")).toBeNull();
  });

  it("keeps the focus on what is left after none of them", async () => {
    phone();
    const a = creating("a1", "p1");
    const b = creating("a2", "p2");
    const list = [a, b];
    decisions(list, (id) => {
      const at = list.findIndex((x) => x.id === id);
      list[at] = { ...list[at]!, status: "dismissed" };
      return { done: list[at]!, list: [...list] };
    });
    await renderApp("/");
    const region = await chat();
    await userEvent.setup().click(await within(region).findByRole("button", { name: "None of them" }));
    await waitFor(() => expect(document.activeElement).toHaveClass("status-dismissed"));
  });

  it("gives the main button to the oldest single action when an older one waits in a choice", async () => {
    phone();
    serve({ actions: [creating("a1", "p1"), creating("a2", "p2"), act("a3", { type: "create_task", proposal: { title: "Other" } })] });
    await renderApp("/");
    const region = await chat();
    expect(await within(region).findByRole("button", { name: "Create the task" })).toHaveClass("primary");
    expect(region.querySelectorAll(".action-cards .button.primary")).toHaveLength(1);
  });

  it("gives the links of a run's left out projects a full touch target", async () => {
    phone();
    serve({ live: { runId: "r1", state: "answered", uncovered: [{ projectId: "p2", name: "Blog", reason: "no_runner" }] } });
    await renderApp("/");
    const note = await within(await chat()).findByTestId("chat-uncovered");
    for (const link of within(note).getAllByRole("link")) expect(link).toHaveClass("tap-link");
  });
});
