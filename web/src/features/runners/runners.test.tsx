import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { EnrollmentToken, Me, Project, Runner } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, renderApp } from "../../test/render";

const TOKEN = "rtok_abcdefghijklmnopqrstuvwxyz0123456789ABCDEF";
const FP = "SHA256:WdYR/VIHb2knhxnmd3MKU6WpNAryvOmk4PylABREeIs";
const alpha: Project = { id: "p1", slug: "alpha", name: "Alpha", createdAt: "2026-11-24T10:00:00Z", myRole: "owner" };
const beta: Project = { id: "p2", slug: "beta", name: "Beta", createdAt: "2026-11-24T10:00:00Z", myRole: "owner" };

const pending: Runner = {
  id: "r1",
  status: "pending",
  fingerprint: FP,
  publicKey: "2hznQhRgvaYtn8K3hLubpx7uDIisg76parXO5pADfQA=",
  hostname: "wsl-box",
  os: "linux",
  arch: "amd64",
  version: "0.1.0",
  enrolledAt: "2026-11-24T10:00:00Z",
  approvedAt: null,
  disabledAt: null,
  revokedAt: null,
  lastSeenAt: null,
  projects: [],
  availability: "never_connected",
  lastHeartbeatAt: null,
  capabilities: null,
};

describe("machines list (owner)", () => {
  it("adds a runner with a one-time token and an install hint without the token", async () => {
    const tokens: EnrollmentToken[] = [];
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/runners", () => json([pending, { ...pending, id: "r2", hostname: "mac-mini", os: "darwin", arch: "arm64", status: "approved", projects: [{ id: "p1", name: "Alpha" }] }])),
      http.get("/api/runners/enrollment-tokens", () => json(tokens)),
      http.post("/api/runners/enrollment-tokens", () => {
        const tok: EnrollmentToken = { id: "t1", state: "pending", createdAt: "2026-11-24T10:00:00Z", expiresAt: "2026-11-24T10:10:00Z" };
        tokens.push(tok);
        return json({ enrollmentToken: tok, token: TOKEN, install: { server: "", version: "", ciWorkloads: false } }, 201);
      }),
      http.post("/api/runners/enrollment-tokens/t1/revoke", () => {
        tokens[0] = { ...tokens[0]!, state: "revoked" };
        return new Response(null, { status: 204 });
      }),
    );
    const { container, client } = await renderApp("/machines");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { level: 1, name: "Machines" })).toBeInTheDocument();
    const row = (await screen.findByRole("link", { name: "wsl-box" })).closest("tr")!;
    expect(within(row).getByText("Waiting for approval")).toBeInTheDocument();
    const mac = within(screen.getByRole("main")).getByRole("link", { name: "mac-mini" }).closest("tr")!;
    expect(within(mac).getByText("Never connected")).toBeInTheDocument(); // one status: its connection once approved
    expect(within(mac).getByText("Alpha")).toBeInTheDocument();
    await expectAccessible(container);

    await user.click(screen.getByRole("button", { name: "Add machine" }));
    const dialog = await screen.findByRole("dialog", { name: "Add machine" });
    expect(within(dialog).getByRole("heading", { name: "Add machine" })).toHaveFocus();
    expect(await within(dialog).findByText(TOKEN)).toBeInTheDocument();
    expect(within(dialog).getByText(/runner --server http:\/\/localhost:3000$/).textContent).not.toContain(TOKEN); // never on the command line
    await expectAccessible(container);
    await user.click(within(dialog).getByRole("button", { name: "Close" }));
    expect(screen.queryByText(TOKEN)).not.toBeInTheDocument();
    expect(JSON.stringify(client.getMutationCache().getAll().map((m) => m.state.data))).not.toContain(TOKEN);

    const tokenRow = (await screen.findByRole("cell", { name: "Waiting" })).closest("tr")!;
    await user.click(within(tokenRow).getByRole("button", { name: "Revoke" }));
    const confirm = screen.getByRole("alertdialog", { name: "Revoke this connection token?" });
    await user.click(within(confirm).getByRole("button", { name: "Revoke" }));
    await expectStatus("The connection token is revoked.");
  });

  it("explains why a token can no longer be revoked", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/runners", () => json([])),
      http.get("/api/runners/enrollment-tokens", () => json([{ id: "t1", state: "pending", createdAt: "2026-11-24T10:00:00Z", expiresAt: "2026-11-24T10:10:00Z" }])),
      http.post("/api/runners/enrollment-tokens/t1/revoke", () => json({ error: "validation", message: "token_not_pending", field: "token" }, 422)),
    );
    await renderApp("/machines");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Revoke" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Revoke" }));
    expect(await screen.findByText(/no longer waiting: it was used, revoked or has expired/)).toBeInTheDocument();
  });

  it("explains the empty state and works in Russian", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/runners", () => json([])),
      http.get("/api/runners/enrollment-tokens", () => json([])),
    );
    const { container } = await renderApp("/machines", "ru");
    expect(await screen.findByRole("heading", { level: 1, name: "Машины" })).toBeInTheDocument();
    expect(await screen.findByText("Машин пока нет")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Добавить машину" })).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("is not offered to other users", async () => {
    const member: Me = { id: "u2", login: "bob", role: "user", mustChangePassword: false };
    server.use(http.get("/api/auth/me", () => json(member)));
    await renderApp("/machines");
    expect(await screen.findByRole("heading", { name: "Only for the Owner" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Machines" })).not.toBeInTheDocument();
  });
});

describe("a machine's approval and access (owner)", () => {
  it("shows the fingerprint to verify and approves with explicit projects", async () => {
    let runner = pending;
    let approved: unknown;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha, beta])),
      http.get("/api/runners/r1", () => json(runner)),
      http.post("/api/runners/r1/approve", async ({ request }) => {
        approved = await request.json();
        runner = { ...runner, status: "approved", approvedAt: "2026-11-24T10:05:00Z", projects: [{ id: "p2", name: "Beta" }] };
        return json(runner);
      }),
      http.post("/api/runners/r1/disable", () => {
        runner = { ...runner, status: "disabled" };
        return json(runner);
      }),
    );
    const { container } = await renderApp("/machines/r1");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { level: 1, name: "wsl-box" })).toBeInTheDocument();
    const verify = await screen.findByRole("region", { name: "Verify the fingerprint" });
    expect(within(verify).getByText(FP)).toBeInTheDocument();
    expect(within(verify).getByText("ai-runner fingerprint")).toBeInTheDocument();
    await expectAccessible(container);

    await user.click(screen.getByRole("button", { name: "Approve machine" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Choose at least one project.");
    expect(screen.getByRole("checkbox", { name: "Alpha" })).toHaveFocus();
    await user.click(screen.getByRole("checkbox", { name: "Beta" }));
    await user.click(screen.getByRole("button", { name: "Approve machine" }));
    await expectStatus("wsl-box is approved.");
    expect(approved).toEqual({ projectIds: ["p2"] });
    expect(screen.getByText("Never connected")).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Verify the fingerprint" })).not.toBeInTheDocument();
    await user.click(screen.getByRole("tab", { name: "Access and details" }));
    expect(await screen.findByRole("checkbox", { name: "Beta" })).toBeChecked();

    await user.click(screen.getByRole("button", { name: "Disable" }));
    await user.click(within(screen.getByRole("alertdialog", { name: "Disable wsl-box?" })).getByRole("button", { name: "Disable" }));
    await expectStatus("wsl-box is disabled.");
    expect(screen.getByRole("button", { name: "Enable" })).toBeInTheDocument();
  });

  it("rejects a pending runner by revoking it", async () => {
    let runner = pending;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/runners/r1", () => json(runner)),
      http.post("/api/runners/r1/revoke", () => {
        runner = { ...runner, status: "revoked", revokedAt: "2026-11-24T10:05:00Z" };
        return json(runner);
      }),
    );
    await renderApp("/machines/r1?tab=access");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Revoke" }));
    const dialog = screen.getByRole("alertdialog", { name: "Revoke wsl-box?" });
    await user.click(within(dialog).getByRole("button", { name: "Revoke" }));
    await expectStatus("wsl-box is revoked.");
    expect(screen.getByText(/can never connect again/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Approve machine" })).not.toBeInTheDocument();
  });

  it("shows not found for an unknown runner", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/runners/zz", () => apiError(404, "not_found")));
    await renderApp("/machines/zz");
    expect(await screen.findByRole("heading", { name: "Machine not found" })).toBeInTheDocument();
  });
});

describe("runner parallel-step limit (KIN-116)", () => {
  const approved: Runner = {
    ...pending,
    status: "approved",
    approvedAt: "2026-11-24T10:05:00Z",
    projects: [{ id: "p1", name: "Alpha" }],
    availability: "online",
    capabilities: { os: "linux", arch: "amd64", wsl: false, strictEgress: false, tools: [], reportedAt: "2026-11-24T11:00:00Z",
      maxParallelSteps: 4 },
    maxParallelSteps: null,
    effectiveMaxParallelSteps: 4,
  };

  /** `busy` steps on r1 (as the scheduler counts them) plus a planning run, which does not count against the limit. */
  const queues = (busy: number, truncated = false) => {
    const item = (kind: string, i: number) => ({ id: `${kind}${i}`, kind, taskId: "t1", taskTitle: "T", projectId: "p1", phase: "implement",
      agent: "codex", status: "running", position: 0, runnerId: "r1", eligibleRunners: [], since: "2026-11-24T11:00:00Z" });
    const running = [...Array.from({ length: busy }, (_, i) => item("step", i)), item("planning", 0)];
    return { generatedAt: "2026-11-24T11:00:00Z", paused: false, truncated, runners: [{ id: "r1", name: "wsl-box", availability: "online",
      maxParallel: 4, busy: running.length, running, queued: [] }], agents: [], running, queue: [] };
  };

  it("criterion 1+2: a slider 1–6 (the platform ceiling) with presets, saved once per move; running steps against the effective limit; clears to the flag", async () => {
    let current: Runner = approved;
    const bodies: unknown[] = [];
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/runners/r1", () => json(current)),
      http.get("/api/agent-queues", () => json(queues(3))),
      http.put("/api/runners/r1/max-parallel-steps", async ({ request }) => {
        const b = (await request.json()) as { maxParallelSteps: number | null };
        bodies.push(b);
        const n = b.maxParallelSteps;
        current = { ...current, maxParallelSteps: n, effectiveMaxParallelSteps: n === null ? 4 : Math.min(n, 4) };
        return json(current);
      }),
    );
    const { container } = await renderApp("/machines/r1?tab=limits");
    const user = userEvent.setup();
    const section = await screen.findByRole("region", { name: "Parallel steps" });
    expect(within(section).getByText("--max-parallel-steps 4")).toBeInTheDocument();
    const gauge = await within(section).findByRole("progressbar", { name: "Steps running now" });
    await waitFor(() => expect(gauge).toHaveAttribute("aria-valuetext", "3 steps of 4 steps (75%)"));
    const slider = within(section).getByRole("slider", { name: "Owner's limit" });
    expect(slider).toHaveAttribute("min", "1");
    expect(slider).toHaveAttribute("max", "6");
    expect(slider).toHaveAttribute("aria-valuetext", "4 steps");
    expect(slider).toHaveAccessibleDescription(/Not set: the machine's flag applies/);
    expect(within(section).queryByRole("button", { name: "Use the machine's flag" })).toBeNull();
    await expectAccessible(container);

    await user.click(within(section).getByRole("radio", { name: "2" }));
    await expectStatus("Parallel-step limit saved.");
    expect(bodies).toEqual([{ maxParallelSteps: 2 }]);
    await waitFor(() => expect(gauge).toHaveAttribute("aria-valuetext", "3 steps of 2 steps (150%)"));
    expect(within(section).getByText("Over the limit")).toBeInTheDocument();

    await user.click(within(section).getByRole("button", { name: "Use the machine's flag" }));
    await expectStatus("Parallel-step limit cleared: the machine's flag applies.");
    expect(bodies).toEqual([{ maxParallelSteps: 2 }, { maxParallelSteps: null }]);
  });

  it("criterion 2: a refused value is shown on the slider", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/runners/r1", () => json(approved)),
      http.get("/api/agent-queues", () => json(queues(0))),
      http.put("/api/runners/r1/max-parallel-steps", () => apiError(422, "validation", "maxParallelSteps")),
    );
    await renderApp("/machines/r1?tab=limits");
    const user = userEvent.setup();
    const section = await screen.findByRole("region", { name: "Parallel steps" });
    const slider = within(section).getByRole("slider", { name: "Owner's limit" });
    slider.focus();
    await user.keyboard("{ArrowLeft}");
    expect(await within(section).findByText("Choose a whole number from 1 to 6.")).toBeInTheDocument();
    expect(slider).toHaveAccessibleDescription(/^Choose a whole number from 1 to 6\./);
  });

  it("review: the running steps are the steps the limit counts, unknown when the queue is cut", async () => {
    let cut = false;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/runners/r1", () => json(approved)),
      http.get("/api/agent-queues", () => json(queues(2, cut))),
    );
    const { client } = await renderApp("/machines/r1?tab=limits");
    const section = await screen.findByRole("region", { name: "Parallel steps" });
    const gauge = await within(section).findByRole("progressbar", { name: "Steps running now" });
    await waitFor(() => expect(gauge).toHaveAttribute("aria-valuetext", "2 steps of 4 steps (50%)"));
    cut = true;
    await client.invalidateQueries({ queryKey: ["agent-queues"] });
    // Unknown again: the words stay, the gauge goes (KIN-573).
    expect(await within(section).findByText("Use unknown, limit 4 steps")).toBeInTheDocument();
    expect(within(section).queryByRole("progressbar", { name: "Steps running now" })).not.toBeInTheDocument();
  });

  it("review: sets the shown value as the Owner's limit when none is set", async () => {
    const bodies: unknown[] = [];
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/runners/r1", () => json(approved)),
      http.get("/api/agent-queues", () => json(queues(0))),
      http.put("/api/runners/r1/max-parallel-steps", async ({ request }) => {
        const b = (await request.json()) as { maxParallelSteps: number | null };
        bodies.push(b);
        return json({ ...approved, maxParallelSteps: b.maxParallelSteps });
      }),
    );
    await renderApp("/machines/r1?tab=limits");
    const user = userEvent.setup();
    const section = await screen.findByRole("region", { name: "Parallel steps" });
    await user.click(within(section).getByRole("button", { name: "Set the limit to 4 steps" }));
    await expectStatus("Parallel-step limit saved.");
    expect(bodies).toEqual([{ maxParallelSteps: 4 }]);
    expect(within(section).queryByRole("button", { name: /Set the limit/ })).toBeNull();
  });

  it("review: saves one at a time and keeps a move in progress when an answer arrives", async () => {
    const bodies: unknown[] = [];
    let release!: () => void;
    const first = new Promise<void>((r) => (release = r));
    let current: Runner = approved;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/runners/r1", () => json(current)),
      http.get("/api/agent-queues", () => json(queues(0))),
      http.put("/api/runners/r1/max-parallel-steps", async ({ request }) => {
        const b = (await request.json()) as { maxParallelSteps: number | null };
        bodies.push(b);
        if (bodies.length === 1) await first;
        current = { ...current, maxParallelSteps: b.maxParallelSteps, effectiveMaxParallelSteps: Math.min(b.maxParallelSteps ?? 4, 4) };
        return json(current);
      }),
    );
    await renderApp("/machines/r1?tab=limits");
    const user = userEvent.setup();
    const section = await screen.findByRole("region", { name: "Parallel steps" });
    await user.click(within(section).getByRole("radio", { name: "2" }));
    await waitFor(() => expect(bodies).toHaveLength(1));
    await user.click(within(section).getByRole("radio", { name: "4" }));
    await new Promise((r) => setTimeout(r, 50));
    expect(bodies).toHaveLength(1); // the second waits for the first
    // A move in progress (not let go yet) is not undone by the answer.
    const slider = within(section).getByRole("slider", { name: "Owner's limit" });
    fireEvent.change(slider, { target: { value: "5" } });
    release();
    await waitFor(() => expect(bodies).toEqual([{ maxParallelSteps: 2 }, { maxParallelSteps: 4 }]));
    await new Promise((r) => setTimeout(r, 50));
    expect(slider).toHaveAttribute("aria-valuetext", "5 steps");
  });

  it("KIN-537: a limit stored above the ceiling is shown at the top of the slider and the effective limit is the ceiling", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/agent-queues", () => json(queues(0))),
      http.get("/api/runners/r1", () => json({ ...approved, maxParallelSteps: 10, effectiveMaxParallelSteps: 6, parallelStepsCeiling: 6 })),
    );
    await renderApp("/machines/r1?tab=limits");
    const section = await screen.findByRole("region", { name: "Parallel steps" });
    const slider = within(section).getByRole("slider", { name: "Owner's limit" });
    expect(slider).toHaveAttribute("max", "6");
    expect(slider).toHaveAttribute("aria-valuetext", "6 steps");
  });

  it("names a runner without any limit, in Russian", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/agent-queues", () => json(queues(1))),
      http.get("/api/runners/r1", () => json({ ...approved, capabilities: { ...approved.capabilities!, maxParallelSteps: 0 },
        effectiveMaxParallelSteps: 0 })),
    );
    await renderApp("/machines/r1?tab=limits", "ru");
    const section = await screen.findByRole("region", { name: "Параллельные шаги" });
    expect(within(section).getAllByText("без лимита")).toHaveLength(2);
    expect(within(section).getByRole("slider", { name: "Лимит владельца" })).toHaveAttribute("aria-valuetext", "6 шагов");
    expect(await within(section).findByText(/, без лимита$|^Неизвестно$/)).toBeInTheDocument();
    expect(within(section).queryByRole("progressbar", { name: "Шагов идёт сейчас" })).not.toBeInTheDocument();
  });
});

describe("runner local seed repositories (KIN-167)", () => {
  const seeded: Runner = {
    ...pending,
    status: "approved",
    approvedAt: "2026-11-24T10:05:00Z",
    projects: [{ id: "p1", name: "Alpha" }],
    availability: "online",
    capabilities: { os: "linux", arch: "amd64", wsl: false, strictEgress: false, tools: [], reportedAt: "2026-11-24T11:00:00Z",
      seededRepos: ["acme/api", "acme/web"] },
  };

  it("lists the repositories the runner fills from a local checkout, names only", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/runners/r1", () => json(seeded)),
    );
    const { container } = await renderApp("/machines/r1?tab=access");
    const section = await screen.findByRole("region", { name: "Capabilities" });
    const list = within(section).getByRole("list", { name: "Local seed repositories" });
    expect(within(list).getAllByRole("listitem").map((li) => li.textContent)).toEqual(["acme/api", "acme/web"]);
    await expectAccessible(container);
  });

  it("says when there is none, in Russian", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/runners/r1", () => json({ ...seeded, capabilities: { ...seeded.capabilities!, seededRepos: [] } })),
    );
    await renderApp("/machines/r1?tab=access", "ru");
    const section = await screen.findByRole("region", { name: "Возможности" });
    expect(within(section).getByText("Локальные копии репозиториев")).toBeInTheDocument();
    expect(within(section).getByText(/Нет: репозитории клонируются с GitHub/)).toBeInTheDocument();
  });
});

describe("runner terminal capability (KIN-138)", () => {
  const online: Runner = {
    ...pending,
    status: "approved",
    approvedAt: "2026-11-24T10:05:00Z",
    availability: "online",
    capabilities: { os: "linux", arch: "amd64", wsl: false, strictEgress: false, tools: [], reportedAt: "2026-11-24T11:00:00Z" },
  };

  it("shows the runner's own terminal flag read-only", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/runners/r1", () => json({ ...online, capabilities: { ...online.capabilities!, terminal: true } })),
    );
    const { container } = await renderApp("/machines/r1?tab=access");
    const section = await screen.findByRole("region", { name: "Capabilities" });
    expect(within(section).getByText("Terminal")).toBeInTheDocument();
    expect(within(section).getByText("Allowed on the machine")).toBeInTheDocument();
    expect(within(section).getByText("--allow-terminal", { selector: "code" }).parentElement).toHaveTextContent(
      "only the machine's own --allow-terminal flag changes this",
    );
    expect(within(section).queryByRole("button")).toBeNull();
    expect(within(section).queryByRole("checkbox")).toBeNull();
    await expectAccessible(container);
  });

  it("shows an off terminal by default, in Russian", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/runners/r1", () => json(online)),
    );
    await renderApp("/machines/r1?tab=access", "ru");
    expect(await screen.findByText("Выключен")).toBeInTheDocument();
    expect(screen.getByText("Терминал")).toBeInTheDocument();
  });
});

describe("runner terminal sessions (KIN-139)", () => {
  const online: Runner = {
    ...pending,
    status: "approved",
    approvedAt: "2026-11-24T10:05:00Z",
    availability: "online",
    capabilities: { os: "linux", arch: "amd64", wsl: false, strictEgress: false, tools: [], terminal: true, reportedAt: "2026-11-24T11:00:00Z" },
  };

  it("lists open sessions and lets the Owner end one", async () => {
    let open = [{ id: "S1", userId: "u1", login: "owner", ip: "203.0.113.7", openedAt: "2026-11-24T11:00:00Z",
      lastInputAt: "2026-11-24T11:01:00Z", bytesIn: 10, bytesOut: 2048 }];
    let killed = "";
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/runners/r1", () => json(online)),
      http.get("/api/runners/r1/terminal/sessions", () => json(open)),
      http.get("/api/runners/r1/terminal/recordings", () =>
        json({ enabled: true, recordings: [{ session: "S0", size: 4096, modifiedAt: "2026-11-24T09:00:00Z" }] })),
      http.delete("/api/runners/r1/terminal/sessions/:sid", ({ params }) => {
        killed = String(params.sid);
        open = [];
        return new Response(null, { status: 204 });
      }),
    );
    const { container } = await renderApp("/machines/r1?tab=access");
    const user = userEvent.setup();
    const section = await screen.findByRole("region", { name: "Terminal sessions" });
    expect(await within(section).findByText(/owner from 203\.0\.113\.7/)).toBeInTheDocument();
    const rec = within(section).getByRole("link", { name: /Session of/ });
    expect(rec).toHaveAttribute("href", "/api/runners/r1/terminal/recordings/S0");
    expect(within(section).getByText(/typed input is never stored/)).toBeInTheDocument();
    await expectAccessible(container);
    await user.click(within(section).getByRole("button", { name: "End session" }));
    const dialog = await screen.findByRole("alertdialog", { name: "End the terminal session?" });
    await user.click(within(dialog).getByRole("button", { name: "End session" }));
    await expectStatus("Terminal session ended");
    expect(killed).toBe("S1");
    expect(await within(section).findByText("No terminal session is open on this machine.")).toBeInTheDocument();
  });

  it("speaks Russian", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/runners/r1", () => json(online)),
    );
    await renderApp("/machines/r1?tab=access", "ru");
    expect(await screen.findByText("На этой машине нет открытых сессий терминала.")).toBeInTheDocument();
    expect(screen.queryByText("Записи")).toBeNull();
  });
});

describe("runner page layout (KIN-181)", () => {
  const runner: Runner = {
    ...pending,
    status: "approved",
    approvedAt: "2026-11-24T10:05:00Z",
    projects: [{ id: "p1", name: "Alpha" }],
    availability: "online",
    capabilities: { os: "linux", arch: "amd64", wsl: false, strictEgress: false, tools: [], reportedAt: "2026-11-24T11:00:00Z",
      terminal: false, seededRepos: [], maxParallelSteps: 0 },
    effectiveMaxParallelSteps: 0,
  };
  const flagsIn = (el: HTMLElement) =>
    Array.from(el.querySelectorAll("code.cli-flag")).map((c) => c.textContent);

  it("keeps every CLI flag of the page whole, in Russian", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/runners/r1", () => json(runner)),
    );
    const { container } = await renderApp("/machines/r1?tab=access", "ru");
    const caps = await screen.findByRole("region", { name: "Возможности" });
    expect(flagsIn(caps)).toEqual(["--allow-terminal", "--repo-seed"]);
    expect(within(caps).getByText(/меняется только флагом/).textContent).toContain("флагом --allow-terminal на самой машине");
    expect(flagsIn(screen.getByRole("region", { name: "Терминал машины" }))).toEqual(["--allow-terminal"]);
    await userEvent.setup().click(screen.getByRole("tab", { name: "Лимиты и политика" }));
    expect(flagsIn(await screen.findByRole("region", { name: "Параллельные шаги" }))).toEqual(["--max-parallel-steps"]);
    await expectAccessible(container);
  });

  it("puts the parallel-step limit in a card like every other section", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/runners/r1", () => json(runner)),
    );
    await renderApp("/machines/r1?tab=limits");
    const parallel = await screen.findByRole("region", { name: "Parallel steps" });
    expect(parallel).toHaveClass("card");
    expect(parallel.querySelector(".card")).toBeNull(); // no card nested in the card
  });

  // KIN-186: the project choice is headed like the cards above it, and Disable/Revoke sit in their own card.
  it("heads the projects card like the others and keeps Disable and Revoke in a card", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/runners/r1", () => json(runner)),
    );
    await renderApp("/machines/r1?tab=access");
    expect(await screen.findByRole("heading", { level: 2, name: "Projects this machine may work on" })).toBeInTheDocument();
    expect(screen.getByRole("group", { name: "Projects this machine may work on" })).toBeInTheDocument();
    const access = screen.getByRole("region", { name: "Turn off or revoke" });
    expect(access).toHaveClass("card");
    expect(within(access).getByRole("button", { name: "Disable" })).toBeInTheDocument();
    expect(within(access).getByRole("button", { name: "Revoke" })).toBeInTheDocument();
  });
});

describe("adding a machine with step-up (KIN-442)", () => {
  it("creates the enrolment token after the step-up", async () => {
    let posts = 0;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/runners", () => json([])),
      http.get("/api/runners/enrollment-tokens", () => json([])),
      http.post("/api/runners/enrollment-tokens", () => {
        if (++posts === 1) return json({ error: "step_up_required", message: "confirm", scope: "enrollment_token:create", tier: "dangerous", methods: ["password"] }, 403);
        const tok: EnrollmentToken = { id: "t1", state: "pending", createdAt: "2026-11-24T10:00:00Z", expiresAt: "2026-11-24T10:10:00Z" };
        return json({ enrollmentToken: tok, token: TOKEN, install: { server: "", version: "", ciWorkloads: false } }, 201);
      }),
      http.post("/api/auth/step-up", () => json({ status: "granted", scope: "enrollment_token:create", method: "password", expiresAt: "2026-11-24T10:05:00Z" })),
    );
    const { container } = await renderApp("/machines");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Add machine" }));
    const stepUp = await screen.findByRole("alertdialog", { name: "Confirm it’s you" });
    expect(stepUp).toHaveAccessibleDescription(/Creating a token that connects a machine/);
    await expectAccessible(container);
    await user.type(within(stepUp).getByLabelText("Your password"), "correct horse battery");
    await user.click(within(stepUp).getByRole("button", { name: "Confirm with password" }));
    const dialog = await screen.findByRole("dialog", { name: "Add machine" });
    expect(await within(dialog).findByText(TOKEN)).toBeInTheDocument();
    expect(posts).toBe(2);
  });
});
