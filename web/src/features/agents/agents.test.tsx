import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type {
  AgentBinding,
  AgentBindingRequest,
  AgentSettings,
  Me,
  Project,
  ProjectAgentSettings,
} from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, renderApp } from "../../test/render";

const bindings: AgentBinding[] = [
  {
    role: "planner",
    primary: { agent: "claude", model: "" },
    fallback: [{ agent: "codex", model: "" }],
    strategy: "ordered",
    source: "default",
    updatedBy: "",
    updatedAt: null,
  },
  {
    role: "implementer",
    primary: { agent: "codex", model: "gpt-5" },
    fallback: [],
    strategy: "ordered",
    source: "global",
    updatedBy: "owner",
    updatedAt: "2026-11-25T10:00:00Z",
  },
  {
    role: "reviewer",
    primary: { agent: "codex", model: "" },
    fallback: [{ agent: "claude", model: "" }],
    strategy: "different-from-author",
    source: "default",
    updatedBy: "",
    updatedAt: null,
  },
];

const settings: AgentSettings = {
  switches: [
    {
      agent: "claude",
      enabled: true,
      set: false,
      updatedBy: "",
      updatedAt: null,
    },
    {
      agent: "codex",
      enabled: false,
      set: true,
      updatedBy: "owner",
      updatedAt: "2026-11-25T10:00:00Z",
    },
  ],
  bindings,
  cooldowns: [
    {
      runnerId: "r-wsl",
      agent: "claude",
      startedAt: "2026-11-25T12:30:00Z",
      until: "2026-11-25T13:00:00Z",
      reason: "usage limit reached",
      cause: "rate_limit",
      strikes: 1,
      parked: false,
    },
    {
      runnerId: "r-mac",
      agent: "codex",
      startedAt: "2026-11-25T13:00:00Z",
      until: "2026-12-02T13:00:00Z",
      reason: "not logged in",
      cause: "auth",
      strikes: 4,
      parked: true,
    },
  ],
};

describe("agents page (Owner)", () => {
  it("shows switches, bindings and cool-downs, and is accessible", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/agents", () => json(settings)),
    );
    const { container } = await renderApp("/agents");
    const enable = await screen.findByRole("button", { name: "Enable Codex" });
    expect(within(enable.closest("tr")!).getByText("Disabled")).toBeInTheDocument();
    const roles = screen.getByRole("table", { name: "Who does what" });
    const implementer = within(roles).getByText("Coder").closest("tr")!;
    expect(implementer).toHaveTextContent("Writes the code");
    expect(implementer).toHaveTextContent("Codex gpt-5");
    expect(implementer).toHaveTextContent("The Owner");
    expect(within(roles).getByText("Planner").closest("tr")).toHaveTextContent("Claude Code");
    expect(screen.getByText("usage limit reached")).toBeInTheDocument();
    // KIN-279: the page shows what is set; no field until "Change".
    expect(screen.queryByRole("combobox")).not.toBeInTheDocument();
    // The emergency stop stands apart from the everyday switches.
    const emergency = screen.getByRole("region", { name: "Emergency stop" });
    expect(within(emergency).getByRole("button", { name: "Emergency stop Codex" })).toBeInTheDocument();
    expect(within(emergency).queryByRole("button", { name: /Disable|Enable/ })).not.toBeInTheDocument();
    await expectAccessible(container);
    await userEvent.setup().click(within(roles).getByRole("button", { name: /Reviewer/ }));
    const dialog = screen.getByRole("dialog", { name: "Reviewer: who does it" });
    expect(within(dialog).getByRole("combobox", { name: "Who reviews" })).toHaveValue("different-from-author");
    await expectAccessible(dialog);
  });

  it("KIN-408 criterion 2+3: shows the time a hold has left as a gauge against its window, in both languages", async () => {
    // A rate limit whose CLI named a reset 2 h after the hold began (no client-side copy of the hold rules).
    const startedAt = new Date(Date.now() - 30 * 60_000 + 30_000).toISOString();
    const until = new Date(Date.now() + 90 * 60_000 + 30_000).toISOString();
    const unknown = { ...settings.cooldowns[0]!, runnerId: "r-old", startedAt: null, until };
    const held: AgentSettings = { ...settings, cooldowns: [{ ...settings.cooldowns[0]!, startedAt, until }, settings.cooldowns[1]!, unknown] };
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/agents", () => json(held)),
    );
    const { container } = await renderApp("/agents");
    await screen.findAllByRole("progressbar", { name: "Time left" });
    const gauge = screen.getByRole("progressbar", { name: "Time left" });
    expect(gauge).toHaveAttribute("aria-valuetext", "1 hr 30 min of 2 hr");
    expect(Number(gauge!.getAttribute("value"))).toBeCloseTo(75, 0);
    expect(screen.getByText("Waiting for you (4 holds in a row)")).toBeInTheDocument(); // parked: words only
    // A hold stored before its start was kept: the time left in words, no share and so no gauge (KIN-573).
    expect(screen.getByText("1 hr 30 min left").closest(".meter")).toHaveClass("meter-muted");
    await expectAccessible(container);

    await renderApp("/agents", "ru");
    expect((await screen.findAllByRole("progressbar", { name: "Осталось" }))[0]).toHaveAttribute("aria-valuetext", expect.stringMatching(/^1 ч 30 мин из 2 ч$/));
  });

  it("marks a logged-out CLI ready again (KIN-83)", async () => {
    const calls: string[] = [];
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/agents", () => json(settings)),
      http.post("/api/agents/cooldowns/:runner/:agent/ready", ({ params }) => {
        calls.push(`ready ${params.runner} ${params.agent}`);
        return new Response(null, { status: 204 });
      }),
    );
    await renderApp("/agents");
    const row = (await screen.findByText("not logged in")).closest("tr")!;
    expect(within(row).getByText("Logged out")).toBeInTheDocument();
    expect(
      within(row).getByText("Waiting for you (4 holds in a row)"),
    ).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(
      within(row).getByRole("button", {
        name: "Codex on r-mac is ready again",
      }),
    );
    await expectStatus("Codex on r-mac is used again.");
    expect(calls).toEqual(["ready r-mac codex"]);
  });

  it("treats a hold already lifted as done (KIN-83 review)", async () => {
    let lifted = false;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/agents", () =>
        json(lifted ? { ...settings, cooldowns: [] } : settings),
      ),
      http.post("/api/agents/cooldowns/:runner/:agent/ready", () => {
        lifted = true;
        return apiError(404, "not_found");
      }),
    );
    await renderApp("/agents");
    const user = userEvent.setup();
    await user.click(
      await screen.findByRole("button", {
        name: "Codex on r-mac is ready again",
      }),
    );
    expect(
      await screen.findByText("No program is waiting for a limit or a sign-in."),
    ).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("disables a CLI and confirms an emergency stop", async () => {
    const calls: string[] = [];
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/agents", () => json(settings)),
      http.put("/api/agents/switches/:agent", async ({ params, request }) => {
        calls.push(
          `switch ${params.agent} ${JSON.stringify(await request.json())}`,
        );
        return new Response(null, { status: 204 });
      }),
      http.post("/api/agents/switches/:agent/emergency-stop", ({ params }) => {
        calls.push(`stop ${params.agent}`);
        return json({ stopped: 2 });
      }),
    );
    await renderApp("/agents");
    const user = userEvent.setup();
    await user.click(
      await screen.findByRole("button", { name: "Disable Claude Code" }),
    );
    await expectStatus(
      "Claude Code disabled. Running sessions finish; no new ones start.",
    );
    await user.click(
      screen.getByRole("button", { name: "Emergency stop Claude Code" }),
    );
    const dialog = screen.getByRole("alertdialog", {
      name: "Stop Claude Code now?",
    });
    await user.click(within(dialog).getByRole("button", { name: "Stop now" }));
    await expectStatus("Claude Code stopped: 2 sessions cancelled.");
    expect(calls).toEqual(['switch claude {"enabled":false}', "stop claude"]);
  });

  it("keeps the server's field error on its own spare when an earlier one is removed (KIN-635)", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/agents", () => json(settings)),
      http.put("/api/agents/bindings/implementer", () =>
        json({ error: "validation", message: "model_format", field: "fallback[1].model" }, 422)),
    );
    await renderApp("/agents");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Change who does it: Coder" }));
    const form = screen.getByRole("dialog", { name: "Coder: who does it" });
    const add = within(form).getByRole("button", { name: "Add a spare" });
    await user.click(add);
    await user.click(add);
    const program = (group: string) => within(within(form).getByRole("group", { name: group })).getByRole("combobox", { name: "Program" });
    await user.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(program("Spare 2")).toBeInvalid());
    await user.click(within(form).getByRole("button", { name: "Remove spare 1" }));
    expect(program("Spare 1")).toBeInvalid(); // the one the server refused, under its new number
    await user.click(within(form).getByRole("button", { name: "Remove spare 1" }));
    expect(program("Main")).toBeValid();
    expect(within(form).queryByRole("alert")).not.toBeInTheDocument();
  });

  it("saves a binding with a fallback and shows a field error from the server", async () => {
    let body: AgentBindingRequest | undefined;
    let first = true;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/agents", () => json(settings)),
      http.put("/api/agents/bindings/implementer", async ({ request }) => {
        body = (await request.json()) as AgentBindingRequest;
        if (first) {
          first = false;
          return json(
            {
              error: "validation",
              message: "model_format",
              field: "fallback[0].model",
            },
            422,
          );
        }
        return new Response(null, { status: 204 });
      }),
    );
    await renderApp("/agents");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Change who does it: Coder" }));
    const form = screen.getByRole("dialog", { name: "Coder: who does it" });
    await user.click(within(form).getByRole("button", { name: "Add a spare" }));
    const fb = within(form).getByRole("group", { name: "Spare 1" });
    await user.selectOptions(
      within(fb).getByRole("combobox", { name: "Program" }),
      "claude",
    );
    await user.type(within(fb).getByRole("textbox", { name: "Model" }), "opus");
    await user.click(
      within(form).getByRole("button", { name: "Save" }),
    );
    expect(
      await within(fb).findByText(/Use letters, digits/),
    ).toBeInTheDocument();
    await user.click(
      within(form).getByRole("button", { name: "Save" }),
    );
    await expectStatus("Coder: saved.");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(body).toEqual({
      primary: { agent: "codex", model: "gpt-5" },
      fallback: [{ agent: "claude", model: "opus" }],
      strategy: "ordered",
    });
  });

  it("is shown in Russian", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/agents", () => json(settings)),
    );
    await renderApp("/agents", "ru");
    expect(
      await screen.findByRole("heading", { name: "Агенты", level: 1 }),
    ).toBeInTheDocument();
    expect(
      await screen.findByRole("button", { name: "Аварийно остановить Codex" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Изменить, кто выполняет: Ревьюер" }),
    ).toBeInTheDocument();
  });
});

describe("project agents panel (Project Admin)", () => {
  const admin: Me = {
    id: "u2",
    login: "alice",
    role: "user",
    mustChangePassword: false,
  };
  const web: Project = {
    id: "p1",
    slug: "web",
    name: "Web",
    myRole: "project_admin",
    createdAt: "2026-11-24T10:00:00Z",
  };
  const project: ProjectAgentSettings = {
    projectId: "p1",
    agents: [
      {
        agent: "claude",
        global: true,
        project: {
          agent: "claude",
          enabled: true,
          set: false,
          updatedBy: "",
          updatedAt: null,
        },
        effective: true,
      },
      {
        agent: "codex",
        global: false,
        project: {
          agent: "codex",
          enabled: false,
          set: true,
          updatedBy: "alice",
          updatedAt: null,
        },
        effective: false,
      },
    ],
    bindings: bindings.map((b) =>
      b.role === "implementer" ? { ...b, source: "project" } : b,
    ),
  };

  it("disables a CLI in the project; a CLI the Owner disabled cannot be enabled", async () => {
    let calls = 0;
    server.use(
      http.get("/api/auth/me", () => json(admin)),
      http.get("/api/projects/p1", () => json(web)),
      http.get("/api/projects/p1/members", () => json([])),
      http.get("/api/projects/p1/risk-policy", () =>
        apiError(403, "forbidden"),
      ),
      http.get("/api/projects/p1/youtrack", () => apiError(404, "not_bound")),
      http.get("/api/projects/p1/agents", () => json(project)),
      http.put("/api/projects/p1/agents/switches/:agent", () => {
        calls++;
        return new Response(null, { status: 204 });
      }),
    );
    const { container } = await renderApp("/projects/p1/agents");
    const row = (
      await screen.findByText("Only the Owner can enable it")
    ).closest("tr")!;
    expect(
      within(row).getByText("Only the Owner can enable it"),
    ).toBeInTheDocument();
    expect(within(row).queryByRole("button")).toBeNull();
    const user = userEvent.setup();
    await user.click(
      screen.getByRole("button", {
        name: "Disable Claude Code in this project",
      }),
    );
    await waitFor(() => expect(calls).toBe(1));
    await expectAccessible(container);
    await user.click(screen.getByRole("button", { name: "Change who does it: Coder" }));
    expect(
      within(screen.getByRole("dialog")).getByRole("button", { name: "Use the common choice" }),
    ).toBeInTheDocument();
  });
});
