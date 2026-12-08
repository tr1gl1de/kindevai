import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { EnrollmentToken, Me, Project, Runner } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, renderApp } from "../../test/render";
import { needsHttpsForRemote } from "./api";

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

describe("runners list (owner)", () => {
  it("adds a runner with a one-time token and an install hint without the token", async () => {
    const tokens: EnrollmentToken[] = [];
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/runners", () => json([pending, { ...pending, id: "r2", hostname: "mac-mini", os: "darwin", arch: "arm64", status: "approved", projects: [{ id: "p1", name: "Alpha" }] }])),
      http.get("/api/runners/enrollment-tokens", () => json(tokens)),
      http.post("/api/runners/enrollment-tokens", () => {
        const tok: EnrollmentToken = { id: "t1", state: "pending", createdAt: "2026-11-24T10:00:00Z", expiresAt: "2026-11-24T10:10:00Z" };
        tokens.push(tok);
        return json({ enrollmentToken: tok, token: TOKEN }, 201);
      }),
      http.post("/api/runners/enrollment-tokens/t1/revoke", () => {
        tokens[0] = { ...tokens[0]!, state: "revoked" };
        return new Response(null, { status: 204 });
      }),
    );
    const { container, client } = await renderApp("/runners");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { level: 1, name: "Runners" })).toBeInTheDocument();
    const row = (await screen.findByRole("link", { name: "wsl-box" })).closest("tr")!;
    expect(within(row).getByText("Waiting for approval")).toBeInTheDocument();
    expect(within(row).getByText(FP)).toBeInTheDocument();
    expect(within(row).getByText("linux/amd64")).toBeInTheDocument();
    const mac = within(screen.getByRole("main")).getByRole("link", { name: "mac-mini" }).closest("tr")!;
    expect(within(mac).getByText("Approved")).toBeInTheDocument();
    expect(within(mac).getByText("Alpha")).toBeInTheDocument();
    await expectAccessible(container);

    await user.click(screen.getByRole("button", { name: "Add runner" }));
    const secret = await screen.findByRole("region", { name: "Enrollment token" });
    expect(within(secret).getByRole("heading", { name: "Enrollment token" })).toHaveFocus();
    expect(within(secret).getByText(TOKEN)).toBeInTheDocument();
    const command = within(secret).getByText("ai-runner enroll --server http://localhost:3000");
    expect(command.textContent).not.toContain(TOKEN); // the token never goes on the command line
    expect(within(secret).getByRole("button", { name: "Copy token" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Add runner" })).toBeDisabled();
    await expectAccessible(container);
    await user.click(within(secret).getByRole("button", { name: "Done" }));
    expect(screen.queryByText(TOKEN)).not.toBeInTheDocument();
    expect(JSON.stringify(client.getMutationCache().getAll().map((m) => m.state.data))).not.toContain(TOKEN);

    const tokenRow = (await screen.findByRole("cell", { name: "Waiting" })).closest("tr")!;
    await user.click(within(tokenRow).getByRole("button", { name: "Revoke" }));
    const dialog = screen.getByRole("alertdialog", { name: "Revoke this enrollment token?" });
    await user.click(within(dialog).getByRole("button", { name: "Revoke" }));
    await expectStatus("The enrollment token is revoked.");
  });

  it("explains why a token can no longer be revoked", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/runners", () => json([])),
      http.get("/api/runners/enrollment-tokens", () => json([{ id: "t1", state: "pending", createdAt: "2026-11-24T10:00:00Z", expiresAt: "2026-11-24T10:10:00Z" }])),
      http.post("/api/runners/enrollment-tokens/t1/revoke", () => json({ error: "validation", message: "token_not_pending", field: "token" }, 422)),
    );
    await renderApp("/runners");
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
    const { container } = await renderApp("/runners", "ru");
    expect(await screen.findByRole("heading", { level: 1, name: "Раннеры" })).toBeInTheDocument();
    expect(await screen.findByText("Раннеров пока нет")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Подключить раннер" })).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("is not offered to other users", async () => {
    const member: Me = { id: "u2", login: "bob", role: "user", mustChangePassword: false };
    server.use(http.get("/api/auth/me", () => json(member)));
    await renderApp("/runners");
    expect(await screen.findByRole("heading", { name: "Page not found" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Runners" })).not.toBeInTheDocument();
  });
});

describe("runner card (owner)", () => {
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
    const { container } = await renderApp("/runners/r1");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { level: 1, name: "wsl-box" })).toBeInTheDocument();
    const verify = screen.getByRole("region", { name: "Verify the fingerprint" });
    expect(within(verify).getByText(FP)).toBeInTheDocument();
    expect(within(verify).getByText("ai-runner fingerprint")).toBeInTheDocument();
    await expectAccessible(container);

    await user.click(screen.getByRole("button", { name: "Approve runner" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Choose at least one project.");
    expect(screen.getByRole("checkbox", { name: "Alpha" })).toHaveFocus();
    await user.click(screen.getByRole("checkbox", { name: "Beta" }));
    await user.click(screen.getByRole("button", { name: "Approve runner" }));
    await expectStatus("wsl-box is approved.");
    expect(approved).toEqual({ projectIds: ["p2"] });
    expect(screen.getByText("Approved")).toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "Beta" })).toBeChecked();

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
    await renderApp("/runners/r1");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Revoke" }));
    const dialog = screen.getByRole("alertdialog", { name: "Revoke wsl-box?" });
    await user.click(within(dialog).getByRole("button", { name: "Revoke" }));
    await expectStatus("wsl-box is revoked.");
    expect(screen.getByText(/can never connect again/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Approve runner" })).not.toBeInTheDocument();
  });

  it("shows not found for an unknown runner", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/runners/zz", () => apiError(404, "not_found")));
    await renderApp("/runners/zz");
    expect(await screen.findByRole("heading", { name: "Runner not found" })).toBeInTheDocument();
  });
});

describe("needsHttpsForRemote", () => {
  it("warns only for plain HTTP on a non-loopback host", () => {
    expect(needsHttpsForRemote("http://192.168.1.5:8080")).toBe(true);
    expect(needsHttpsForRemote("http://localhost:8080")).toBe(false);
    expect(needsHttpsForRemote("http://127.0.0.1:8080")).toBe(false);
    expect(needsHttpsForRemote("https://ai.example.com")).toBe(false);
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

  it("sets, validates and clears the Owner's limit next to the runner's flag", async () => {
    let current: Runner = approved;
    const bodies: unknown[] = [];
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/runners/r1", () => json(current)),
      http.put("/api/runners/r1/max-parallel-steps", async ({ request }) => {
        const b = (await request.json()) as { maxParallelSteps: number | null };
        bodies.push(b);
        const n = b.maxParallelSteps;
        current = { ...current, maxParallelSteps: n, effectiveMaxParallelSteps: n === null ? 4 : Math.min(n, 4) };
        return json(current);
      }),
    );
    const { container } = await renderApp("/runners/r1");
    const user = userEvent.setup();
    const section = await screen.findByRole("region", { name: "Parallel steps" });
    expect(within(section).getByText("--max-parallel-steps 4")).toBeInTheDocument();
    expect(within(section).getByText("4 steps")).toBeInTheDocument();
    const input = within(section).getByRole("spinbutton", { name: "Owner's limit" });
    await user.type(input, "70");
    await user.click(within(section).getByRole("button", { name: "Save limit" }));
    expect(await within(section).findByText("Enter a whole number from 1 to 64, or leave it empty.")).toBeInTheDocument();
    expect(bodies).toEqual([]);
    await user.clear(input);
    await user.type(input, "2");
    await user.click(within(section).getByRole("button", { name: "Save limit" }));
    await expectStatus("Parallel-step limit saved.");
    const saved = screen.getByRole("region", { name: "Parallel steps" });
    expect(within(saved).getByText("2 steps")).toBeInTheDocument();
    const field = within(saved).getByRole("spinbutton", { name: "Owner's limit" });
    expect(field).toHaveValue(2);
    await user.clear(field);
    await user.click(within(saved).getByRole("button", { name: "Save limit" }));
    await expectStatus("Parallel-step limit saved.");
    expect(bodies).toEqual([{ maxParallelSteps: 2 }, { maxParallelSteps: null }]);
    await expectAccessible(container);
  });

  it("names a runner without any limit, in Russian", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/runners/r1", () => json({ ...approved, capabilities: { ...approved.capabilities!, maxParallelSteps: 0 },
        effectiveMaxParallelSteps: 0 })),
    );
    await renderApp("/runners/r1", "ru");
    const section = await screen.findByRole("region", { name: "Параллельные шаги" });
    expect(within(section).getAllByText("без лимита")).toHaveLength(2);
    expect(within(section).getByRole("spinbutton", { name: "Лимит владельца" })).toBeInTheDocument();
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
    const { container } = await renderApp("/runners/r1");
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
    await renderApp("/runners/r1", "ru");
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
    const { container } = await renderApp("/runners/r1");
    const section = await screen.findByRole("region", { name: "Capabilities" });
    expect(within(section).getByText("Terminal")).toBeInTheDocument();
    expect(within(section).getByText("Allowed on the runner host")).toBeInTheDocument();
    expect(within(section).getByText("--allow-terminal", { selector: "code" }).parentElement).toHaveTextContent(
      "only the runner's own --allow-terminal flag changes this",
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
    await renderApp("/runners/r1", "ru");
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
    const { container } = await renderApp("/runners/r1");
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
    expect(await within(section).findByText("No terminal session is open on this runner.")).toBeInTheDocument();
  });

  it("speaks Russian", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/runners/r1", () => json(online)),
    );
    await renderApp("/runners/r1", "ru");
    expect(await screen.findByText("На этом раннере нет открытых сессий терминала.")).toBeInTheDocument();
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
    const { container } = await renderApp("/runners/r1", "ru");
    const caps = await screen.findByRole("region", { name: "Возможности" });
    expect(flagsIn(caps)).toEqual(["--allow-terminal", "--repo-seed"]);
    expect(within(caps).getByText(/меняется только флагом/).textContent).toContain("флагом --allow-terminal на самом раннере");
    const parallel = screen.getByRole("region", { name: "Параллельные шаги" });
    expect(flagsIn(parallel)).toEqual(["--max-parallel-steps"]);
    expect(flagsIn(screen.getByRole("region", { name: "Терминал раннера" }))).toEqual(["--allow-terminal"]);
    await expectAccessible(container);
  });

  it("puts the parallel-step limit in a card like every other section", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/runners/r1", () => json(runner)),
    );
    await renderApp("/runners/r1");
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
    await renderApp("/runners/r1");
    expect(await screen.findByRole("heading", { level: 2, name: "Projects this runner may work on" })).toBeInTheDocument();
    expect(screen.getByRole("group", { name: "Projects this runner may work on" })).toBeInTheDocument();
    const access = screen.getByRole("region", { name: "Runner access" });
    expect(access).toHaveClass("card");
    expect(within(access).getByRole("button", { name: "Disable" })).toBeInTheDocument();
    expect(within(access).getByRole("button", { name: "Revoke" })).toBeInTheDocument();
  });
});
