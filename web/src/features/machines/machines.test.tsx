// KIN-275: one list and one page for what used to be a server and a runner.
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { CLIStatus, Me, NodeMetrics, Runner, RunnerCheck } from "../../api/types";
import { primaryOverflow } from "../../test/hierarchy";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";

const GiB = 1024 ** 3;
const at = "2026-12-12T10:00:00Z";
const cli = (name: string, x: Partial<CLIStatus> = {}): CLIStatus =>
  ({ name, installed: true, version: "2.0.1", login: "signed_in", reportedAt: at, signIn: null, installable: true, install: null, ...x });
const ready: Runner = {
  id: "r1", status: "approved", fingerprint: "SHA256:x", publicKey: "k", hostname: "build-01", os: "linux", arch: "amd64",
  version: "v1.5.0", agentVersion: "v1.5.0", agentStatus: "current", enrolledAt: at, approvedAt: at, disabledAt: null, revokedAt: null, lastSeenAt: at,
  projects: [{ id: "p1", name: "Alpha" }], availability: "online", lastHeartbeatAt: at, usage: [], clis: [cli("claude"), cli("codex")],
  capabilities: { os: "linux", arch: "amd64", wsl: false, strictEgress: false, tools: [], terminal: true, reportedAt: at },
};
const passed: RunnerCheck = {
  runnerId: "r1", mode: "check", decidedAt: at, supported: true, strict: false, expectedIpv4: "203.0.113.7", expectedIpv6: "", state: "passed", code: "",
  routes: [{ clis: ["claude"], ipv4: "203.0.113.7", ipv6: "", ipv6Open: false, confirmIpv6: "", code: "", verdict: "" }], checkedAt: at,
};
const undecided: RunnerCheck = { ...passed, mode: "undecided", decidedAt: null, expectedIpv4: "", state: "unknown" };
const metrics: NodeMetrics = {
  sampledAt: at, receivedAt: at, stale: false, history: [],
  metrics: {
    intervalSec: 10, ageSeconds: 10, cpu: { usagePercent: 37, cores: 16 },
    memory: { totalBytes: 64 * GiB, availableBytes: 40 * GiB, swapTotalBytes: 8 * GiB, swapUsedBytes: GiB },
    filesystems: [{ mount: "/", totalBytes: 512 * GiB, availableBytes: 341 * GiB }, { mount: "/data", totalBytes: 100 * GiB, availableBytes: 3 * GiB },
      { mount: "/spare", totalBytes: 100 * GiB, availableBytes: 90 * GiB }],
  },
  hardware: { cpuModel: "EPYC", cores: 8, threads: 16, memoryBytes: 64 * GiB, kernel: "6.8", cgroupV2: true },
};

function serve(runners: Runner[], checks: RunnerCheck[] = [passed]) {
  const now = { runners, checks };
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([{ id: "p1", slug: "alpha", name: "Alpha", createdAt: at, myRole: "owner" }])),
    http.get("/api/runners", () => json(now.runners)),
    http.get("/api/runners/:id", ({ params }) => {
      const r = now.runners.find((x) => x.id === params.id);
      return r ? json(r) : apiError(404, "not_found");
    }),
    http.get("/api/network/runner-checks", () => json(now.checks)),
    http.get("/api/runners/:id/metrics", () => json(metrics)),
    http.get("/api/provisioning/jobs", () => json({ jobs: [] })),
    http.get("/api/runners/:id/governor-decisions", () => json({ decisions: [] })),
    http.get("/api/runners/:id/budget", () => apiError(404, "not_found")),
    http.get("/api/runners/:id/resource-policy", () => apiError(404, "not_found")),
    http.get("/api/storage/machines/:id", () => json({ id: "r1", days: 7, volumes: [], history: {}, consumers: null })),
  );
  return now;
}
const main = () => within(screen.getByRole("main"));
const tab = (name: string | RegExp) => screen.findByRole("tab", { name });
const setup = () => screen.findByRole("region", { name: /gets no tasks yet/ });

describe("addresses from before the machines (bookmarks, Telegram, docs)", () => {
  it.each([
    ["/runners/r1", "Overview"],
    ["/servers/r1", "Overview"],
    ["/servers/r1?tab=resources", "Overview"],
    ["/servers/r1?tab=inventory", "Access and details"],
    ["/servers/r1?tab=workloads", "GitHub runners"],
    ["/servers/r1?tab=policies", "Limits and policy"],
    ["/machines/r1?tab=storage", "Storage"],
    ["/machines/r1?tab=nonsense", "Overview"],
  ])("%s opens the machine at %s", async (path, name) => {
    serve([ready]);
    await renderApp(path);
    expect(await screen.findByRole("heading", { level: 1, name: "build-01" })).toBeInTheDocument();
    expect(await tab(name)).toHaveAttribute("aria-selected", "true");
  });

  it("keeps the rest of an address: an SSH addition in progress", async () => {
    serve([]);
    let asked = "";
    server.use(http.get("/api/provisioning/jobs/:id", ({ params }) => {
      asked = String(params.id);
      return apiError(404, "not_found");
    }));
    await renderApp("/servers/add?job=j7");
    expect(await screen.findByRole("heading", { level: 1, name: "Add machine via SSH" })).toBeInTheDocument();
    await waitFor(() => expect(asked).toBe("j7"));
  });

  it("are not offered to other users", async () => {
    const member: Me = { id: "u2", login: "bob", role: "user", mustChangePassword: false };
    server.use(http.get("/api/auth/me", () => json(member)));
    await renderApp("/servers/r1");
    expect(await screen.findByRole("heading", { name: "Only for the Owner" })).toBeInTheDocument();
  });
});

describe("the list of machines", () => {
  const row = async (name: string) => {
    await screen.findByRole("heading", { level: 1, name: "Machines" });
    return (await main().findByRole("link", { name })).closest("tr")!;
  };

  it("shows each machine once with one status and names what it still needs, with the way to it", async () => {
    const fresh = { ...ready, id: "r2", hostname: "fresh", clis: [cli("claude", { login: "signed_out" })] };
    const waits: Runner = { ...ready, id: "r3", hostname: "waits", status: "pending", availability: "never_connected", projects: [] };
    const lost: Runner = { ...ready, id: "r4", hostname: "lost", availability: "unreachable" };
    serve([ready, fresh, waits, lost], [passed, { ...undecided, runnerId: "r2" }, { ...undecided, runnerId: "r3" }, { ...passed, runnerId: "r4" }]);
    const { container } = await renderApp("/machines");
    const r = await row("build-01");
    expect(r.querySelectorAll("td .badge, th .badge")).toHaveLength(1);
    expect(within(r).getByText("Online")).toBeInTheDocument();
    expect(within(r).queryByRole("link", { name: /Set up/ })).not.toBeInTheDocument();
    expect(await within(await row("fresh")).findByText("AI program")).toBeInTheDocument();
    expect(within(await row("fresh")).getByRole("link", { name: "Set up fresh" })).toHaveAttribute("href", "/machines/r2");
    expect(within(await row("waits")).getByText("Waiting for approval")).toBeInTheDocument();
    expect(within(await row("waits")).getByText("Approval")).toBeInTheDocument(); // first things first
    expect(within(await row("lost")).getByText("Unreachable")).toBeInTheDocument();
    expect(within(await row("lost")).queryByRole("link", { name: /Set up/ })).not.toBeInTheDocument();
    expect(primaryOverflow(container)).toEqual([]);
    await expectAccessible(container);
  });

  it("asks about a machine that still works without the IPv4 check", async () => {
    serve([ready], [{ ...passed, mode: "legacy" }]);
    await renderApp("/machines");
    expect(await within(await row("build-01")).findByRole("link", { name: "Decide about its IPv4" })).toHaveAttribute("href", "/machines/r1?tab=access");
  });

  it("leaves revoked machines out until they are asked for", async () => {
    serve([ready, { ...ready, id: "r2", hostname: "old-box", status: "revoked" }]);
    await renderApp("/machines");
    await row("build-01");
    expect(main().queryByRole("link", { name: "old-box" })).not.toBeInTheDocument();
    await userEvent.setup().click(screen.getByRole("checkbox", { name: "Show 1 revoked" }));
    expect(within(await row("old-box")).getByText("Revoked")).toBeInTheDocument();
  });

  it("says that the IPv4 decisions are missing instead of calling every machine ready", async () => {
    serve([ready]);
    server.use(http.get("/api/network/runner-checks", () => apiError(500, "internal")));
    await renderApp("/machines");
    expect(await screen.findByText(/Could not load the IPv4 decisions/)).toBeInTheDocument();
    expect(await row("build-01")).toBeInTheDocument();
  });

  it("has one way to add a machine: the command, with SSH in the same dialog", async () => {
    serve([ready]);
    server.use(http.post("/api/runners/enrollment-tokens", () =>
      json({ enrollmentToken: { id: "t1", state: "pending", createdAt: at, expiresAt: at }, token: "one-time", install: { server: "", version: "", ciWorkloads: false } }, 201)));
    await renderApp("/machines");
    await userEvent.setup().click(await screen.findByRole("button", { name: "Add machine" }));
    const dialog = await screen.findByRole("dialog", { name: "Add machine" });
    expect(await within(dialog).findByRole("button", { name: "Copy command" })).toBeInTheDocument();
    expect(within(dialog).getByRole("link", { name: "Connect over SSH" })).toHaveAttribute("href", "/machines/add");
  });
});

describe("what a machine still needs, on its first tab", () => {
  it("says nothing about a machine that is ready, and shows its load, work and AI CLIs", async () => {
    serve([ready]);
    server.use(
      http.get("/api/ghrunners", () => json({ runners: [
        { id: "g1", nodeId: "r1", name: "ci-1", repository: "acme/web", resources: {}, desired: "running", actual: "busy", reportedAt: at },
        { id: "g2", nodeId: "r1", name: "ci-2", repository: "acme/web", resources: {}, desired: "running", actual: "idle", reportedAt: at },
      ] })),
      http.get("/api/agent-queues", () => json({ generatedAt: at, paused: false, agents: [], running: [], queue: [], truncated: false, runners: [{
        id: "r1", name: "build-01", availability: "online", maxParallel: 2, busy: 1, queued: [{ id: "q2" }],
        running: [{ id: "q1", taskId: "t1", taskTitle: "Add Apple Pay", agent: "codex", phase: "implement", status: "running", startedAt: at, elapsedMs: 120_000 }],
      }] })),
    );
    const { container } = await renderApp("/machines/r1");
    const load = await screen.findByRole("region", { name: "Load" });
    expect(within(load).getByRole("progressbar", { name: "Disk /data" }).closest("ul")).not.toHaveClass("card-rows"); // one group of meters, no box each (KIN-486)
    // The main disk and the one that is filling up; the rest is on the Work tab.
    expect(within(load).getAllByRole("progressbar").map((b) => b.getAttribute("aria-label") ?? b.getAttribute("aria-labelledby") ?? "")).toHaveLength(5);
    expect(within(load).getByRole("progressbar", { name: "Disk /data" })).toBeInTheDocument();
    expect(within(load).queryByRole("progressbar", { name: "Disk /spare" })).not.toBeInTheDocument();
    const now = screen.getByRole("region", { name: "Running now" });
    expect(within(now).getByRole("link", { name: "Add Apple Pay" })).toHaveAttribute("href", "/tasks/t1");
    expect(within(now).getByRole("link", { name: "ci-1" })).toHaveAttribute("href", "/github-runners/g1");
    expect(within(now).queryByText("ci-2")).not.toBeInTheDocument();
    expect(within(now).getByText("1 task waits for this machine")).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "AI programs" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: /gets no tasks yet/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Public IPv4 for AI programs" })).not.toBeInTheDocument();
    expect(screen.getByText(/linux\/amd64 · v1\.5\.0 · 16 CPUs · /)).toBeInTheDocument();
    expect(container.querySelectorAll(".page-head .badge")).toHaveLength(1);
    expect(primaryOverflow(container)).toEqual([]);
    await expectAccessible(container);
  });

  it("KIN-635: says plainly that a task waits when the reason is newer than this page", async () => {
    serve([ready]);
    server.use(
      http.get("/api/agent-queues", () => json({ generatedAt: at, paused: false, agents: [], running: [], queue: [], truncated: false, runners: [{
        id: "r1", name: "build-01", availability: "online", maxParallel: 2, busy: 1, queued: [],
        running: [{ id: "q1", taskId: "t1", taskTitle: "Add Apple Pay", status: "running", waitReason: "brand_new", startedAt: at, elapsedMs: 1000 }],
      }] })),
    );
    await renderApp("/machines/r1");
    const now = await screen.findByRole("region", { name: "Running now" });
    expect(await within(now).findByText("Waiting")).toBeInTheDocument();
    expect(now).not.toHaveTextContent("queues.wait_");
  });

  it("asks nothing about the IPv4 while the check is off (KIN-571)", async () => {
    serve([ready], [undecided]);
    await renderApp("/machines/r1");
    await screen.findByRole("region", { name: "AI programs" });
    expect(screen.queryByRole("region", { name: /gets no tasks yet/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Public IPv4 for AI programs" })).not.toBeInTheDocument();
    await userEvent.setup().click(await tab("Access and details"));
    expect(await screen.findByRole("region", { name: "Public IPv4 for AI programs" })).toBeInTheDocument();
  });

  it.each([
    ["en", "The IPv4 check is on. Waiting for this machine to report its address.", "Open the check", "Access and details"],
    ["ru", "Проверка IPv4 включена. Ждём, когда машина сообщит свой адрес.", "Открыть проверку", "Доступ и сведения"],
  ] as const)("says that it waits for the address while a check that is on has no result (%s)", async (lng, text, open, access) => {
    serve([ready], [{ ...passed, state: "unknown", routes: [], checkedAt: null }]);
    const { container } = await renderApp("/machines/r1", lng);
    expect(await screen.findByText(text)).toBeInTheDocument();
    expect(screen.queryByText(/paused|на паузе|gets no AI work yet|не получает работу/)).not.toBeInTheDocument();
    await expectAccessible(container);
    await userEvent.setup().click(screen.getByRole("button", { name: open }));
    expect(await tab(access)).toHaveAttribute("aria-selected", "true");
  });

  it("puts a failed IPv4 check on the first tab until it passes, then goes on", async () => {
    const now = serve([ready], [{ ...passed, state: "failed", code: "egress_ip_mismatch", expectedIpv4: "198.51.100.1", decidedAt: "2026-12-11T10:00:00Z" }]);
    server.use(http.put("/api/network/runner-checks/r1", () => {
      now.checks = [passed];
      return json(passed);
    }));
    const { container } = await renderApp("/machines/r1");
    const todo = await setup();
    expect(todo).toHaveAccessibleName("This machine gets no tasks yet: 1 step left");
    expect(within(todo).getAllByRole("listitem").map((li) => li.dataset.state)).toEqual(["done", "done", "todo", "done"]);
    const card = screen.getByRole("region", { name: "Public IPv4 for AI programs" });
    await expectAccessible(container);
    const user = userEvent.setup();
    await user.click(within(todo).getByRole("button", { name: "Confirm or skip" }));
    expect(card).toHaveFocus();
    await user.click(within(card).getByRole("button", { name: "Confirm 203.0.113.7" }));
    await expectStatus("The address of build-01 is confirmed.");
    expect(card).not.toBeInTheDocument();
    expect(todo).not.toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 1, name: "build-01" })).toHaveFocus(); // the pressed button is gone
    // It stays within reach, to change or to skip later.
    await user.click(await tab("Access and details"));
    expect(await screen.findByRole("region", { name: "Public IPv4 for AI programs" })).toBeInTheDocument();
  });

  it("keeps what is typed when the address turns right by itself", async () => {
    const now = serve([ready], [{ ...passed, state: "failed", code: "egress_ip_mismatch" }]);
    await renderApp("/machines/r1");
    expect(within(await setup()).getByText(/agents are paused on it/)).toBeInTheDocument();
    const card = screen.getByRole("region", { name: "Public IPv4 for AI programs" });
    const user = userEvent.setup();
    await user.click(within(card).getByText("Enter addresses"));
    const field = within(card).getByRole("textbox", { name: /IPv4/ });
    await user.clear(field);
    await fill(user, field, "198.51.100.0/28");
    now.checks = [passed];
    await waitFor(() => expect(screen.queryByRole("region", { name: /gets no tasks yet/ })).not.toBeInTheDocument(), { timeout: 10_000 });
    expect(field).toBeInTheDocument();
    expect(field).toHaveValue("198.51.100.0/28");
  });

  it("offers no install on a disabled machine", async () => {
    serve([{ ...ready, status: "disabled", clis: [cli("claude", { installed: false })] }]);
    await renderApp("/machines/r1");
    await setup();
    expect(screen.queryByRole("button", { name: /Install/ })).not.toBeInTheDocument();
  });

  it("offers installing a CLI when none can work, and only folds the how-to of a second one away", async () => {
    const signIn = { exact: true, options: [{ method: "device_code" as const, commands: ["codex login"] }] };
    const now = serve([{ ...ready, clis: [cli("claude", { installed: false, version: "", login: "unknown", install: { exact: true, command: "install claude" } }), cli("codex", { login: "signed_out", signIn })] }]);
    await renderApp("/machines/r1");
    const user = userEvent.setup();
    await user.click(within(await setup()).getByRole("button", { name: "Install or sign in" }));
    const clis = screen.getByRole("region", { name: "AI programs" });
    expect(clis).toHaveFocus();
    expect(within(clis).getByRole("button", { name: "Install Claude Code" })).toBeEnabled();
    expect(within(clis).getByText("codex login").closest("details")).toBeNull();
    now.runners = [{ ...now.runners[0]!, clis: [cli("claude"), cli("codex", { login: "signed_out", signIn })] }];
    await waitFor(() => expect(screen.queryByRole("region", { name: /gets no tasks yet/ })).not.toBeInTheDocument(), { timeout: 15_000 });
    expect(within(clis).getByText("codex login").closest("details")).not.toBeNull();
  }, 30_000);

  it("shows a pending machine its approval and the steps after it, in Russian", async () => {
    serve([{ ...ready, status: "pending", availability: "never_connected", projects: [], clis: [cli("claude", { installed: null, login: "unknown" })] }], []); // no check before the approval
    const { container } = await renderApp("/machines/r1", "ru");
    const todo = await screen.findByRole("region", { name: "Машина пока не получает задачи: осталось 2 шага" });
    expect(within(todo).getByRole("button", { name: "Сравнить и одобрить" })).toBeInTheDocument();
    expect(within(todo).queryByText("Внешний IPv4")).not.toBeInTheDocument();
    expect(within(todo).queryByRole("button", { name: "Подтвердить или пропустить" })).not.toBeInTheDocument(); // its card comes with the approval
    expect(screen.getByRole("region", { name: "Сверьте отпечаток" })).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "Одобрить машину" })).toBeInTheDocument();
    expect(screen.getAllByRole("tab").map((x) => x.textContent)).toEqual(["Обзор", "Доступ и сведения"]);
    await expectAccessible(container);
  });

  it("explains a machine that stopped answering, and turns on a disabled one in place", async () => {
    const now = serve([{ ...ready, availability: "unreachable" }]);
    const first = await renderApp("/machines/r1");
    expect(within(await setup()).getByText(/stopped answering/)).toBeInTheDocument();
    expect(within(await setup()).getByRole("link", { name: "Why a machine does not connect" })).toHaveAttribute("href", expect.stringContaining("/troubleshooting/#machine"));
    first.unmount();
    now.runners = [{ ...ready, status: "disabled", availability: "unreachable" }];
    server.use(http.post("/api/runners/r1/enable", () => {
      now.runners = [ready];
      return json(ready);
    }));
    await renderApp("/machines/r1");
    await userEvent.setup().click(within(await setup()).getByRole("button", { name: "Enable" }));
    await expectStatus("build-01 is enabled.");
  });

  it("sends a machine without projects to choose them", async () => {
    serve([{ ...ready, projects: [] }]);
    await renderApp("/machines/r1");
    await userEvent.setup().click(within(await setup()).getByRole("button", { name: "Choose projects" }));
    expect(await screen.findByRole("group", { name: "Projects this machine may work on" })).toBeInTheDocument();
    expect(await tab("Access and details")).toHaveAttribute("aria-selected", "true");
  });
});

/** Every action of the former server and runner pages, and the tab it is on now. */
const ACTIONS: [string, string, "button" | "link" | "checkbox" | "spinbutton" | "slider" | "radio", string | RegExp][] = [
  ["overview", "AI programs", "button", "Install Codex"],
  ["overview", "Kindevai program", "button", "Update the program"],
  ["work", "Work", "link", "Open the whole queue"],
  ["github", "GitHub runners", "link", "Manage GitHub runners"],
  ["github", "GitHub runners", "link", "Deploy runners"],
  ["limits", "Limits of AI programs", "button", "Refresh"],
  ["limits", "Parallel steps", "slider", "Owner's limit"],
  ["limits", "Parallel steps", "radio", "4"],
  ["limits", "Resource policy", "link", "Edit policy, budget and schedule"],
  ["storage", "Repository mirrors", "button", /unused mirrors/],
  ["access", "Projects this machine may work on", "button", "Save projects"],
  ["access", "Public IPv4 for AI programs", "button", "Check now"],
  ["access", "Public IPv4 for AI programs", "checkbox", /Skip the IPv4 check/],
  ["access", "Public IPv4 for AI programs", "button", "Save addresses"],
  ["access", "Machine terminal", "button", "Open terminal"],
  ["access", "Terminal sessions", "button", "End session"],
  ["access", "Terminal sessions", "link", /Session of/],
  ["access", "Turn off or revoke", "button", "Disable"],
  ["access", "Turn off or revoke", "button", "Revoke"],
];

describe("every action of the two former pages", () => {
  it.each(ACTIONS)("%s: %s → %s %s", async (on, card, role, name) => {
    serve([{
      ...ready, agentStatus: "outdated", controlPlaneVersion: "v1.6.0", capabilities: { ...ready.capabilities!, commands: ["agent.update"] },
      clis: [cli("claude"), cli("codex", { installed: false, login: "unknown" })],
    }]);
    server.use(
      http.get("/api/runners/r1/terminal/sessions", () => json([{ id: "S1", userId: "u1", login: "owner", ip: "203.0.113.7", openedAt: at, lastInputAt: at, bytesIn: 1, bytesOut: 1 }])),
      http.get("/api/runners/r1/terminal/recordings", () => json({ enabled: true, recordings: [{ session: "S0", size: 1, modifiedAt: at }] })),
      http.get("/api/runners/r1/resource-policy", () => json({
        default: true, budget: { cpuMillis: 0, memoryBytes: 0 }, updatedAt: null,
        policy: {
          enabled: true, checkIntervalSec: 15, cooldownSec: 300, autoSuspend: true, autoResume: true, disk: { minFreeBytes: 0 },
          suspend: { cpuAbovePercent: 90, memoryAvailableBelowPercent: 0, minAvailableMemoryBytes: 0, psiMemorySomeAvg60: 0, psiIoFullAvg60: 0, sustainedSec: 60 },
          critical: { memoryAvailableBelowPercent: 0, minAvailableMemoryBytes: 0, forceStop: false },
          recovery: { cpuBelowPercent: 60, memoryAvailableAbovePercent: 0, sustainedSec: 120, startupIntervalSec: 60 },
        },
      })),
    );
    await renderApp(`/machines/r1?tab=${on}`);
    const region = await waitFor(() => {
      const found = screen.queryByRole("region", { name: card }) ?? screen.queryByRole("form", { name: card });
      if (!found) throw new Error(`no card ${card}`);
      return found;
    });
    expect(await within(region).findByRole(role, { name, hidden: true })).toBeInTheDocument();
  });

  it("leads from the heading to the terminal, which opens from its own card", async () => {
    serve([ready]);
    await renderApp("/machines/r1");
    await userEvent.setup().click(await screen.findByRole("button", { name: "Terminal" }));
    const card = await screen.findByRole("region", { name: "Machine terminal" });
    await waitFor(() => expect(card).toHaveFocus());
    expect(within(card).getByRole("button", { name: "Open terminal" })).toBeInTheDocument();
    expect(await tab("Access and details")).toHaveAttribute("aria-selected", "true");
  });

  it("confirms the revocation, which names the machine, and then keeps only what is left to read", async () => {
    const now = serve([ready]);
    server.use(http.post("/api/runners/r1/revoke", () => {
      now.runners = [{ ...ready, status: "revoked", revokedAt: at }];
      return json(now.runners[0]);
    }));
    const { container } = await renderApp("/machines/r1?tab=access");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Revoke" }));
    await user.click(within(screen.getByRole("alertdialog", { name: "Revoke build-01?" })).getByRole("button", { name: "Revoke" }));
    await expectStatus("build-01 is revoked.");
    expect(screen.getByText(/can never connect again/)).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("heading", { level: 1, name: "build-01" })).toHaveFocus()); // the button is gone
    expect(screen.getAllByRole("tab").map((x) => x.textContent)).toEqual(["Access and details", "Limits and policy"]);
    expect(screen.queryByRole("button", { name: /Revoke|Disable|Save projects|Open terminal/ })).not.toBeInTheDocument();
    await expectAccessible(container);
  });
});
