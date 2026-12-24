import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { describe, expect, it } from "vitest";
import type { Me, Project, YouTrackConnection } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";
import type { IntakeSettings, ProjectYouTrack } from "./intakeApi";

const member: Me = { id: "u2", login: "alice", role: "user", mustChangePassword: false };
const alpha: Project = { id: "p1", slug: "alpha", name: "Alpha", createdAt: "2026-11-24T10:00:00Z", myRole: "member" };
const invalid = (code: string, field: string) => HttpResponse.json({ error: "validation", message: code, field }, { status: 422 });

const connection: YouTrackConnection = {
  baseUrl: "https://acme.youtrack.cloud",
  token: { set: true, updatedAt: "2026-11-24T10:00:00Z" },
  updatedAt: "2026-11-24T10:00:00Z",
  check: { status: "ok", detail: "robot", requestedAt: null, checkedAt: null },
};

function settings(over: Partial<IntakeSettings> = {}): IntakeSettings {
  return {
    pollIntervalSeconds: 60,
    webhookSecret: { set: false, updatedAt: null },
    webhookPath: "/api/webhooks/youtrack",
    webhookHeader: "X-Kindevai-Webhook-Secret",
    links: [],
    health: { state: "ok", consecutiveFailures: 0, lastFailureAt: null },
    ...over,
  };
}

function view(over: Partial<ProjectYouTrack> = {}): ProjectYouTrack {
  return {
    connected: true,
    binding: { shortName: "KIN", triggerTag: "kindevai", autoPlan: false },
    status: "ok",
    lastPolledAt: "2026-11-24T10:00:00Z",
    recent: [],
    ...over,
  };
}

function projectRoutes(me: Me, state: { v: ProjectYouTrack }, myRole?: Project["myRole"]) {
  server.use(
    http.get("/api/auth/me", () => json(me)),
    http.get("/api/projects/p1", () => json({ ...alpha, myRole: myRole ?? (me.role === "owner" ? "owner" : "member") })),
    http.get("/api/projects/p1/members", () => json([])),
    http.get("/api/projects/p1/integrations", () => json({ projectId: "p1", youtrackProject: "KIN", repositories: [] })),
    http.get("/api/projects/p1/youtrack", () => json(state.v)),
  );
}

describe("YouTrack intake settings (owner)", () => {
  it.each([
    ["failed", /Not working: no connection to YouTrack/],
    ["none", /The connection is not tested yet/],
  ] as const)("does not say that tasks come in while the connection is %s (KIN-351)", async (status, text) => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/integrations", () => json({ youtrack: { ...connection, check: { ...connection.check, status } } })),
      http.get("/api/integrations/youtrack/intake", () => json(settings())),
    );
    await renderApp("/integrations");
    expect(await screen.findByText(text)).toBeInTheDocument();
    expect(screen.queryByText("Working")).not.toBeInTheDocument();
  });

  it("saves the poll interval, sets a write-only webhook secret and links YouTrack logins", async () => {
    let s = settings();
    const bodies: unknown[] = [];
    const polls: number[] = [];
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/integrations", () => json({ youtrack: connection })),
      http.get("/api/integrations/youtrack/intake", () => json(s)),
      http.put("/api/integrations/youtrack/intake", async ({ request }) => {
        const b = (await request.json()) as { pollIntervalSeconds: number };
        polls.push(b.pollIntervalSeconds);
        s = { ...s, pollIntervalSeconds: b.pollIntervalSeconds };
        return json(s);
      }),
      http.put("/api/integrations/youtrack/webhook", async ({ request }) => {
        bodies.push(await request.json());
        s = { ...s, webhookSecret: { set: true, updatedAt: "2026-11-24T11:00:00Z" } };
        return json(s);
      }),
      http.post("/api/integrations/youtrack/users", async ({ request }) => {
        const b = (await request.json()) as { login: string; youtrackLogin: string };
        if (b.youtrackLogin === "taken") return HttpResponse.json({ error: "youtrack_login_taken", message: "x", field: "youtrackLogin" }, { status: 409 });
        const l = { userId: "u2", login: b.login, youtrackLogin: b.youtrackLogin, updatedAt: "2026-11-24T11:00:00Z" };
        s = { ...s, links: [l] };
        return json(l);
      }),
      http.delete("/api/integrations/youtrack/users/u2", () => {
        s = { ...s, links: [] };
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { container } = await renderApp("/integrations");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { level: 3, name: "Issues that become tasks" })).toBeInTheDocument();
    expect(await screen.findByText(/Off: YouTrack is asked on schedule/)).toBeInTheDocument();
    await expectAccessible(container);

    // KIN-409: a slider with the server's range, saved once when a move ends; out of range is never sent.
    const poll = screen.getByRole("slider", { name: "How often YouTrack is asked" });
    expect(poll).toHaveAttribute("min", "15");
    expect(poll).toHaveAttribute("max", "3600");
    expect(poll).toHaveAttribute("aria-valuetext", "1 min");
    const interval = screen.getByRole("spinbutton", { name: "How often YouTrack is asked: exact value" });
    await user.clear(interval);
    await fill(user, interval, "5");
    await user.tab();
    expect(interval).toHaveValue(15);
    await expectStatus("Poll interval saved.");
    await user.click(screen.getByRole("radio", { name: "5 min" }));
    await waitFor(() => expect(polls).toEqual([15, 300]));
    expect(poll).toHaveAttribute("aria-valuetext", "5 min");
    await user.click(screen.getByRole("button", { name: "Set up the webhook" }));
    const hook = screen.getByRole("dialog", { name: "Webhook (optional)" });
    await user.click(within(hook).getByRole("button", { name: "Generate secret" }));
    const secretInput = within(hook).getByLabelText("Webhook secret");
    const secret = (secretInput as HTMLInputElement).value;
    expect(secret.length).toBeGreaterThanOrEqual(32);
    await user.click(within(hook).getByRole("button", { name: "Save secret" }));
    await expectStatus("Webhook secret saved.");
    expect(bodies).toEqual([{ secret }]);
    expect(document.body.innerHTML).not.toContain(secret);
    expect(await screen.findByText(/Webhook enabled, secret updated/)).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Link a person" }));
    const link = screen.getByRole("dialog", { name: "Link a person" });
    await fill(user, within(link).getByLabelText("Login in Kindevai"), "alice");
    await fill(user, within(link).getByLabelText("YouTrack login"), "taken");
    await user.click(within(link).getByRole("button", { name: "Link" }));
    expect(await within(link).findByText("This YouTrack login is already linked to another account.")).toBeInTheDocument();
    await user.clear(within(link).getByLabelText("YouTrack login"));
    await fill(user, within(link).getByLabelText("YouTrack login"), "a.smith");
    await user.click(within(link).getByRole("button", { name: "Link" }));
    await expectStatus("alice is linked to YouTrack login a.smith.");
    await user.click(await screen.findByRole("button", { name: "Unlink alice" }));
    const dialog = screen.getByRole("alertdialog", { name: "Unlink alice from YouTrack login a.smith?" });
    await user.click(within(dialog).getByRole("button", { name: "Unlink" }));
    await expectStatus("alice unlinked.");
    expect(await screen.findByText("Nobody is linked yet: tagged issues start nothing.")).toBeInTheDocument();
  });
});

describe("YouTrack poll interval slider (KIN-409)", () => {
  const base = () =>
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/integrations", () => json({ youtrack: connection })),
      http.get("/api/integrations/youtrack/intake", () => json(settings())),
    );

  it("shows a refused save on the slider, puts the thumb back on the stored value and lets the same value be tried again (AC 2)", async () => {
    base();
    let puts = 0;
    server.use(http.put("/api/integrations/youtrack/intake", () => (puts++, apiError(503, "unavailable"))));
    const user = userEvent.setup();
    const { container } = await renderApp("/integrations");
    const poll = await screen.findByRole("slider", { name: "How often YouTrack is asked" });
    await user.click(poll);
    await user.keyboard("{ArrowRight}");
    const interval = screen.getByRole("spinbutton", { name: "How often YouTrack is asked: exact value" });
    await waitFor(() => expect(interval).toHaveAttribute("aria-invalid", "true"));
    expect(interval).toHaveValue(60);
    expect(poll).toHaveAttribute("aria-valuetext", "1 min");
    await expectAccessible(container);
    await user.keyboard("{ArrowRight}");
    await waitFor(() => expect(puts).toBe(2));
  });

  it("saves one value at a time: a move during a save is sent after its answer, and the newest value stays", async () => {
    base();
    let release = () => {};
    const puts: number[] = [];
    let stored = settings();
    server.use(
      http.put("/api/integrations/youtrack/intake", async ({ request }) => {
        const b = (await request.json()) as { pollIntervalSeconds: number };
        puts.push(b.pollIntervalSeconds);
        if (b.pollIntervalSeconds === 300) await new Promise<void>((r) => (release = r));
        stored = { ...stored, pollIntervalSeconds: b.pollIntervalSeconds };
        return json(stored);
      }),
      http.get("/api/integrations/youtrack/intake", () => json(stored)),
    );
    const user = userEvent.setup();
    const { client } = await renderApp("/integrations");
    const poll = await screen.findByRole("slider", { name: "How often YouTrack is asked" });
    await user.click(screen.getByRole("radio", { name: "5 min" }));
    await waitFor(() => expect(puts).toEqual([300]));
    await user.click(screen.getByRole("radio", { name: "15 min" }));
    expect(poll).toHaveAttribute("aria-valuetext", "15 min");
    expect(puts).toEqual([300]); // the second waits for the first answer
    release();
    await waitFor(() => expect(puts).toEqual([300, 900]));
    await expectStatus("Poll interval saved.");
    await waitFor(() => expect(client.isMutating()).toBe(0));
    expect(poll).toHaveAttribute("aria-valuetext", "15 min");
  });
});

describe("project YouTrack panel", () => {
  it("lets a member run an issue by ID and explains why an issue got no task", async () => {
    const state = {
      v: view({
        recent: [
          { issueId: "KIN-3", outcome: "rejected", reason: "tag_not_allowed", reporter: "alice.yt", channel: "poll", processedAt: "2026-11-24T10:30:00Z" },
          { issueId: "KIN-2", outcome: "rejected", reason: "not_allowed", reporter: "bob.yt", channel: "poll", processedAt: "2026-11-24T10:00:00Z" },
          { issueId: "KIN-1", outcome: "created", initiator: "alice", taskId: "t1", channel: "poll", processedAt: "2026-11-24T09:00:00Z" },
        ],
      }),
    };
    const runs: unknown[] = [];
    projectRoutes(member, state);
    server.use(
      http.post("/api/projects/p1/youtrack/runs", async ({ request }) => {
        const b = (await request.json()) as { issueId: string };
        runs.push(b);
        if (b.issueId === "X-1") return invalid("issue_project", "issueId");
        const e = { issueId: b.issueId, outcome: "queued" as const, initiator: "alice", channel: "manual" as const, processedAt: "2026-11-24T11:00:00Z" };
        state.v = { ...state.v, recent: [e, ...state.v.recent] };
        return json(e, 202);
      }),
    );
    const { container } = await renderApp("/projects/p1/tracker");
    const user = userEvent.setup();
    expect(await screen.findByText("Issues of YouTrack project KIN tagged “kindevai” become tasks.")).toBeInTheDocument();
    expect(screen.getByText(/Creating an issue is not the same as the right to start an agent/)).toBeInTheDocument();
    expect(screen.getByText(/Whoever applied the trigger tag is not linked to an account that may start agents/)).toBeInTheDocument();
    expect(screen.queryByText("YouTrack: alice.yt")).not.toBeInTheDocument(); // the reporter is not who tagged it
    expect(screen.queryByRole("button", { name: "Change the trigger tag" })).not.toBeInTheDocument(); // Owner only
    await expectAccessible(container);

    await user.click(screen.getByRole("button", { name: "Run by issue ID" }));
    const form = screen.getByRole("dialog", { name: "Run by issue ID" });
    await user.click(within(form).getByRole("button", { name: "Run" }));
    expect(within(form).getByLabelText("Issue ID")).toHaveFocus();
    await fill(user, within(form).getByLabelText("Issue ID"), "X-1");
    await user.click(within(form).getByRole("button", { name: "Run" }));
    expect(await within(form).findByText("This issue belongs to another YouTrack project than the one linked here.")).toBeInTheDocument();
    await user.clear(within(form).getByLabelText("Issue ID"));
    await fill(user, within(form).getByLabelText("Issue ID"), "KIN-5");
    await user.click(within(form).getByRole("button", { name: "Run" }));
    await expectStatus("KIN-5 queued. It appears below once YouTrack answers.");
    expect(await screen.findByText("Queued")).toBeInTheDocument();
    expect(runs).toEqual([{ issueId: "X-1" }, { issueId: "KIN-5" }]);
  });

  it("shows states for an unconnected installation, an unbound project and an outage (RU)", async () => {
    const state = { v: view({ connected: false, binding: null }) };
    projectRoutes(member, state);
    const first = await renderApp("/projects/p1/tracker", "ru");
    expect(await screen.findByText(/YouTrack не подключён/)).toBeInTheDocument();
    first.unmount();

    state.v = view({ binding: null });
    const second = await renderApp("/projects/p1/tracker", "ru");
    expect(await screen.findByText("Проект ещё не привязан к проекту YouTrack.")).toBeInTheDocument();
    second.unmount();

    state.v = view({ status: "degraded", lastPolledAt: null });
    const { container } = await renderApp("/projects/p1/tracker", "ru");
    expect(await screen.findByText(/Проблемы: последние запросы к YouTrack/)).toBeInTheDocument();
    expect(screen.getByText("Ещё не проверялось.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Запустить по ID задачи" })).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("says in plain words that the tag or the project is not in YouTrack (KIN-348)", async () => {
    const state = { v: view({ waiting: "tag_missing" }) };
    projectRoutes(member, state);
    const { container, unmount } = await renderApp("/projects/p1/tracker");
    expect(await screen.findByText(/The tag “kindevai” does not exist in YouTrack yet, or the user whose token/)).toBeInTheDocument();
    expect(screen.getByText(/Open any issue of KIN in YouTrack, add a tag/)).toBeInTheDocument();
    expect(screen.getByText(/Waiting for the tag/)).toBeInTheDocument();
    await expectAccessible(container);
    unmount();

    state.v = view({ waiting: "project_missing" });
    await renderApp("/projects/p1/tracker");
    expect(await screen.findByText(/YouTrack has no project KIN/)).toBeInTheDocument();
    expect(screen.queryByText(/The tag “kindevai” does not exist/)).not.toBeInTheDocument();
  });

  it("lets the Owner change the trigger tag", async () => {
    const state = { v: view() };
    const tags: unknown[] = [];
    projectRoutes(owner, state);
    server.use(
      http.put("/api/projects/p1/integrations/youtrack/trigger", async ({ request }) => {
        const b = (await request.json()) as { triggerTag: string };
        tags.push(b);
        if (b.triggerTag.includes("}")) return invalid("tag_format", "triggerTag");
        state.v = view({ binding: { shortName: "KIN", triggerTag: b.triggerTag, autoPlan: false } });
        return json({ shortName: "KIN", triggerTag: b.triggerTag, autoPlan: false });
      }),
    );
    await renderApp("/projects/p1/tracker");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Change the trigger tag" }));
    const input = await screen.findByLabelText("Trigger tag");
    await user.clear(input);
    await user.type(input, "a}}b");
    await user.click(screen.getByRole("button", { name: "Save tag" }));
    expect(await screen.findByText(/Use up to 50 letters/)).toBeInTheDocument();
    await user.clear(screen.getByLabelText("Trigger tag"));
    await fill(user, screen.getByLabelText("Trigger tag"), "ai run");
    await user.click(screen.getByRole("button", { name: "Save tag" }));
    await expectStatus("Trigger tag saved.");
    expect(await screen.findByText("Issues of YouTrack project KIN tagged “ai run” become tasks.")).toBeInTheDocument();
  });

  it("lets the project admin turn on automatic planning; members only see it (KIN-85)", async () => {
    const state = { v: view() };
    const puts: unknown[] = [];
    projectRoutes(member, state, "project_admin");
    server.use(
      http.put("/api/projects/p1/integrations/youtrack/autoplan", async ({ request }) => {
        const b = (await request.json()) as { autoPlan: boolean };
        puts.push(b);
        state.v = view({ binding: { shortName: "KIN", triggerTag: "kindevai", autoPlan: b.autoPlan } });
        return json(state.v.binding);
      }),
    );
    const first = await renderApp("/projects/p1/tracker");
    const user = userEvent.setup();
    const box = await screen.findByRole("checkbox", { name: "Plan new tasks from YouTrack automatically" });
    expect(box).not.toBeChecked();
    await expectAccessible(first.container);
    await user.click(box);
    await expectStatus("New tasks from YouTrack are now planned automatically.");
    expect(await screen.findByRole("checkbox", { name: "Plan new tasks from YouTrack automatically" })).toBeChecked();
    expect(puts).toEqual([{ autoPlan: true }]);
    first.unmount();

    projectRoutes(member, state);
    await renderApp("/projects/p1/tracker", "ru");
    expect(await screen.findByText("Новые задачи из YouTrack планируются автоматически.")).toBeInTheDocument();
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
  });

  it("lets the project admin map task states to YouTrack states; members only read them (KIN-107)", async () => {
    const state = { v: view({ binding: { shortName: "KIN", triggerTag: "kindevai", autoPlan: false, states: { COMPLETED: "Done" } } }) };
    const puts: unknown[] = [];
    projectRoutes(member, state, "project_admin");
    server.use(
      http.put("/api/projects/p1/integrations/youtrack/states", async ({ request }) => {
        const b = (await request.json()) as { states: Record<string, string> };
        puts.push(b);
        state.v = view({ binding: { shortName: "KIN", triggerTag: "kindevai", autoPlan: false, states: b.states } });
        return json(b);
      }),
    );
    const first = await renderApp("/projects/p1/tracker");
    const user = userEvent.setup();
    expect(await screen.findByText("Completed → Done")).toBeInTheDocument(); // what is set is read without the form
    await user.click(screen.getByRole("button", { name: "Change YouTrack states" }));
    const form = await screen.findByRole("dialog", { name: "YouTrack states" });
    const labels = ["Created, not started", "The plan is being written", "The plan is ready and waits to start", "The plan waits for approval",
      "The agent carries out the plan", "The changes are checked and merged", "Completed", "Stopped and waiting", "Failed", "Cancelled"];
    expect(within(form).getAllByRole("textbox")).toHaveLength(10);
    for (const l of labels) expect(within(form).getByLabelText(l)).toBeInTheDocument();
    expect(within(form).getByLabelText("Completed")).toHaveValue("Done");
    await expectAccessible(first.container);

    // A value YouTrack's command syntax cannot carry is refused on its field, and focus moves there.
    await fill(user, within(form).getByLabelText("The agent carries out the plan"), "In {Progress}");
    await user.click(within(form).getByRole("button", { name: "Save states" }));
    expect(await within(form).findByText("Up to 80 characters, without { } or line breaks.")).toBeInTheDocument();
    expect(within(form).getByLabelText("The agent carries out the plan")).toHaveFocus();
    expect(within(form).getByLabelText("The agent carries out the plan")).toHaveAttribute("aria-invalid", "true");
    expect(puts).toEqual([]);

    await user.clear(within(form).getByLabelText("The agent carries out the plan"));
    await fill(user, within(form).getByLabelText("The agent carries out the plan"), " In Progress ");
    await user.clear(within(form).getByLabelText("Completed")); // empty: no state change for COMPLETED
    await user.click(within(form).getByRole("button", { name: "Save states" }));
    await expectStatus("YouTrack states saved.");
    expect(puts).toEqual([{ states: { RUNNING: "In Progress" } }]);
    first.unmount();

    projectRoutes(member, state);
    await renderApp("/projects/p1/tracker", "ru");
    expect(await screen.findByRole("heading", { name: "Статусы YouTrack" })).toBeInTheDocument();
    expect(screen.getByText("Агент выполняет план → In Progress")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Изменить статусы YouTrack" })).not.toBeInTheDocument();
  });

  it("tells members when no task state is written to YouTrack", async () => {
    projectRoutes(member, { v: view({ binding: { shortName: "KIN", triggerTag: "kindevai", autoPlan: false, states: {} } }) });
    await renderApp("/projects/p1/tracker");
    expect(await screen.findByText("Task states are not written to YouTrack: comments only.")).toBeInTheDocument();
  });
});
