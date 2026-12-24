import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type {
  EnrollmentToken,
  GovernorDecision,
  ManagedRunner,
  NodeBudget,
  NodeMetrics,
  NodePolicy,
  ProvisioningJob,
  Runner,
  ScannedHostKey,
} from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, fill, renderApp } from "../../test/render";

const GiB = 1024 ** 3;
const FP = "SHA256:nThbg6kXUpJWGl7E1IGOCspRomTxdCARLviKw6E5SY8";

const runner: Runner = {
  id: "r1",
  status: "approved",
  fingerprint: "SHA256:runner",
  publicKey: "k",
  hostname: "build-01",
  os: "linux",
  arch: "amd64",
  version: "v0.9.0",
  enrolledAt: "2026-11-24T10:00:00Z",
  approvedAt: "2026-11-24T10:05:00Z",
  disabledAt: null,
  revokedAt: null,
  lastSeenAt: "2026-12-07T10:00:00Z",
  projects: [],
  availability: "online",
  lastHeartbeatAt: "2026-12-07T10:00:00Z",
  capabilities: {
    os: "linux",
    arch: "amd64",
    wsl: false,
    strictEgress: false,
    tools: [{ name: "docker", version: "27.3.1" }, { name: "git", version: "2.47.1" }],
    reportedAt: "2026-12-07T10:00:00Z",
  },
};
const mac: Runner = { ...runner, id: "r2", hostname: "anna-macbook", os: "darwin", arch: "arm64", capabilities: null, availability: "unreachable" };

const metrics: NodeMetrics = {
  sampledAt: "2026-12-07T09:59:50Z",
  receivedAt: "2026-12-07T10:00:00Z",
  stale: false,
  metrics: {
    intervalSec: 10,
    ageSeconds: 10,
    cpu: { usagePercent: 37, cores: 16 },
    memory: { totalBytes: 64 * GiB, availableBytes: 40 * GiB, swapTotalBytes: 8 * GiB, swapUsedBytes: 0 },
    filesystems: [{ mount: "/", totalBytes: 512 * GiB, availableBytes: 341 * GiB }],
    network: [{ interface: "eth0", rxBytesPerSec: 2_500_000, txBytesPerSec: 800_000 }],
    workloads: { cpuPercent: 12, memoryBytes: 6 * GiB },
  },
  hardware: { cpuModel: "AMD EPYC 7543P 32-Core Processor", cores: 8, threads: 16, memoryBytes: 64 * GiB, kernel: "6.8.0-49-generic", cgroupV2: true },
  history: [],
};
const unknown: NodeMetrics = { sampledAt: null, receivedAt: null, stale: true, metrics: null, hardware: null, history: [] };
const budget: NodeBudget = {
  source: "budget",
  capacity: { cpuMillis: 8000, memoryBytes: 32 * GiB },
  allocated: { cpuMillis: 4000, memoryBytes: 16 * GiB },
  available: { cpuMillis: 4000, memoryBytes: 16 * GiB },
  runners: 2,
};
const policy: NodePolicy = {
  default: true,
  budget: { cpuMillis: 8000, memoryBytes: 32 * GiB },
  updatedAt: null,
  policy: {
    enabled: true,
    checkIntervalSec: 15,
    suspend: { cpuAbovePercent: 90, memoryAvailableBelowPercent: 15, minAvailableMemoryBytes: 2 * GiB, psiMemorySomeAvg60: 0, psiIoFullAvg60: 0, sustainedSec: 60 },
    critical: { memoryAvailableBelowPercent: 5, minAvailableMemoryBytes: GiB, forceStop: false },
    recovery: { cpuBelowPercent: 60, memoryAvailableAbovePercent: 30, sustainedSec: 120, startupIntervalSec: 60 },
    disk: { minFreeBytes: 20 * GiB },
    cooldownSec: 300,
    autoSuspend: true,
    autoResume: true,
  },
};
const decision: GovernorDecision = {
  id: "d1",
  runnerId: "g1",
  at: "2026-12-07T09:40:00Z",
  action: "suspend",
  reason: "memory_pressure",
  receivedAt: "2026-12-07T09:40:01Z",
};
const managed: ManagedRunner = {
  id: "g1",
  nodeId: "r1",
  name: "kindevai-build-01-1",
  repository: "acme/web",
  resources: { cpuMillis: 2000, memoryBytes: 8 * GiB, swapBytes: 0, cpuWeight: 100 },
  desired: "running",
  actual: "suspended",
  reason: "memory_pressure",
  reportedAt: "2026-12-07T09:40:00Z",
};

function serveNode(m: NodeMetrics = metrics) {
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/runners", () => json([runner, mac])),
    http.get("/api/runners/r1", () => json(runner)),
    http.get("/api/runners/r1/metrics", () => json(m)),
    http.get("/api/runners/r2/metrics", () => json(unknown)),
    http.get("/api/runners/r1/budget", () => json(budget)),
    http.get("/api/runners/r1/resource-policy", () => json(policy)),
    http.get("/api/runners/r1/governor-decisions", () => json({ decisions: [decision] })),
    http.get("/api/ghrunners", () => json({ runners: [managed] })),
    http.get("/api/provisioning/jobs", () => json({ jobs: [] })),
  );
}

describe("machines list: load, agent and additions", () => {
  it("lists each server with its connection, live load and agent, unknown values as —", async () => {
    serveNode();
    const { container } = await renderApp("/machines");
    expect(await screen.findByRole("heading", { level: 1, name: "Machines" })).toBeInTheDocument();
    const main = screen.getByRole("main");
    const row = (await within(main).findByRole("link", { name: "build-01" })).closest("tr")!;
    expect(row.querySelector("a")).toHaveAttribute("href", "/machines/r1");
    expect(within(row).getByText("Online")).toBeInTheDocument();
    expect(await within(row).findByRole("progressbar", { name: "CPU" })).toHaveAttribute("aria-valuetext", "37%");
    expect(within(row).getByRole("progressbar", { name: "Memory" })).toHaveAttribute("aria-valuetext", expect.stringMatching(/^38%/));
    expect(within(row).getByText("v0.9.0")).toBeInTheDocument();
    const other = within(main).getByRole("link", { name: "anna-macbook" }).closest("tr")!;
    // No data: the dash and its words, no gauge (KIN-573).
    expect(await within(other).findByText("CPU: —")).toHaveClass("visually-hidden");
    expect(within(other).queryByRole("progressbar")).not.toBeInTheDocument();
    await expectAccessible(container);
  });

  it("flags an agent older than the Control Plane on the list and the server page (KIN-231)", async () => {
    const old: Runner = { ...runner, agentVersion: "0.9.0", agentStatus: "outdated", controlPlaneVersion: "1.0.0" };
    serveNode();
    server.use(http.get("/api/runners", () => json([old, mac])), http.get("/api/runners/r1", () => json(old)));
    const { container } = await renderApp("/machines");
    await screen.findByRole("heading", { level: 1, name: "Machines" });
    const row = (await within(screen.getByRole("main")).findByRole("link", { name: "build-01" })).closest("tr")!;
    expect(within(row).getByText("0.9.0")).toBeInTheDocument();
    expect(within(row).getByText("The Kindevai program needs an update")).toHaveAttribute("title", "The panel runs 1.0.0. Update the Kindevai program on this machine.");
    const other = within(screen.getByRole("main")).getByRole("link", { name: "anna-macbook" }).closest("tr")!;
    expect(within(other).queryByText("The Kindevai program needs an update")).not.toBeInTheDocument();
    await expectAccessible(container);
  });

  it("flags an outdated agent on the server page, in Russian too (KIN-231)", async () => {
    const old: Runner = { ...runner, agentVersion: "0.9.0", agentStatus: "outdated", controlPlaneVersion: "1.0.0" };
    serveNode();
    server.use(http.get("/api/runners", () => json([old, mac])), http.get("/api/runners/r1", () => json(old)));
    await renderApp("/machines/r1?tab=access", "ru");
    expect(await screen.findByText("Нужно обновить программу Kindevai")).toHaveAttribute("title", "Панель работает на версии 1.0.0. Обновите программу Kindevai на этой машине.");
  });

  it("says what failed and retries", async () => {
    let down = true;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/provisioning/jobs", () => json({ jobs: [] })),
      http.get("/api/runners", () => (down ? apiError(500, "internal") : json([runner]))),
      http.get("/api/runners/r1/metrics", () => json(metrics)),
    );
    await renderApp("/machines");
    await screen.findByRole("heading", { level: 1, name: "Machines" });
    const main = screen.getByRole("main");
    const retry = await within(main).findByRole("button", { name: "Try again" });
    down = false;
    await userEvent.setup().click(retry);
    expect(await within(main).findByRole("link", { name: "build-01" })).toBeInTheDocument();
  });

  it("lists unfinished provisioning jobs to resume", async () => {
    serveNode();
    const job: ProvisioningJob = { ...awaiting, id: "j7" };
    server.use(http.get("/api/provisioning/jobs", () => json({ jobs: [job] })));
    await renderApp("/machines");
    const jobs = await screen.findByRole("region", { name: "Machine additions" });
    expect(within(jobs).getByRole("link", { name: "203.0.113.10" })).toHaveAttribute("href", "/machines/add?job=j7");
    expect(within(jobs).getByText("Waiting for your confirmation")).toBeInTheDocument();
  });
});

describe("machine page: hardware and load", () => {
  it("keeps the allocated CI limits apart from the actual usage", async () => {
    serveNode();
    const { container } = await renderApp("/machines/r1?tab=work");
    expect(await screen.findByRole("heading", { level: 1, name: "build-01" })).toBeInTheDocument();
    const usage = await screen.findByRole("region", { name: "Actual usage" });
    expect(await within(usage).findByRole("progressbar", { name: "CPU" })).toHaveAttribute("aria-valuetext", "37% · 16 cores");
    expect(within(usage).getByRole("progressbar", { name: "Disk /" })).toBeInTheDocument();
    expect(within(usage).getByRole("progressbar", { name: "Memory" })).toHaveAttribute("aria-valuetext", expect.stringContaining("24 GiB of 64 GiB"));
    await expectAccessible(container);
    await userEvent.setup().click(await screen.findByRole("tab", { name: "GitHub runners · 1" }));
    const limits = await screen.findByRole("region", { name: "Allocated to CI workloads" });
    expect(await within(limits).findByRole("progressbar", { name: "CPU allocated" })).toHaveAttribute("aria-valuetext", "4 of 8 cores (50%)");
    expect(within(limits).getByRole("progressbar", { name: "CI workloads use of the allocation, CPU" })).toBeInTheDocument();
    expect(within(limits).getByText(/2 GitHub runners/)).toBeInTheDocument();
    expect(within(limits).getByRole("progressbar", { name: "Memory allocated" })).toHaveAttribute("aria-valuetext", expect.stringContaining("16 GiB of 32 GiB"));
    await expectAccessible(container);
  });

  it("shows the hardware inventory and what is unknown", async () => {
    serveNode();
    await renderApp("/machines/r1?tab=access");
    const inv = await screen.findByRole("region", { name: "Inventory" });
    expect(await within(inv).findByText("AMD EPYC 7543P 32-Core Processor")).toBeInTheDocument();
    expect(within(inv).getByText("8 cores, 16 threads")).toBeInTheDocument();
    expect(within(inv).getByText("27.3.1")).toBeInTheDocument();
    expect(within(inv).getByText("eth0")).toBeInTheDocument();
    expect(within(inv).getByText("64 GiB")).toBeInTheDocument(); // KIN-415: RAM reconciles with the GiB limits
  });

  it("says when the node never sent metrics instead of showing zeros", async () => {
    serveNode(unknown);
    await renderApp("/machines/r1?tab=work");
    const usage = await screen.findByRole("region", { name: "Actual usage" });
    expect(await within(usage).findByText(/has not sent metrics yet/)).toBeInTheDocument();
    expect(within(usage).getByText("CPU").closest(".meter")).toHaveTextContent("CPU—");
    expect(within(usage).queryByRole("progressbar", { name: "CPU" })).not.toBeInTheDocument();
  });

  it("lists the managed workloads and why they were limited", async () => {
    serveNode();
    await renderApp("/machines/r1?tab=github");
    const row = await screen.findByRole("row", { name: /kindevai-build-01-1/ });
    expect(within(row).getByText("Suspended")).toBeInTheDocument();
    expect(within(row).getByText("Low memory")).toBeInTheDocument();
    expect(within(row).getByText("2 CPU · 8 GiB")).toBeInTheDocument(); // KIN-415
    // KIN-219: each runner opens its GitHub runner page; the card opens the GitHub runners list filtered to the server.
    expect(within(row).getByRole("link", { name: "kindevai-build-01-1" })).toHaveAttribute("href", expect.stringMatching(/^\/github-runners\/[^/?]+$/));
    expect(screen.getByRole("link", { name: "Manage GitHub runners" })).toHaveAttribute("href", "/github-runners?server=r1");
  });

  it("shows the applied policy and the restriction reasons", async () => {
    serveNode();
    await renderApp("/machines/r1?tab=limits");
    const pol = await screen.findByRole("region", { name: "Resource policy" });
    expect(await within(pol).findByText("Default policy")).toBeInTheDocument();
    expect(within(pol).getByText(/^Any of these for 1 min:/)).toBeInTheDocument();
    expect(within(pol).getAllByRole("listitem").map((li) => li.textContent)).toEqual(
      expect.arrayContaining(["CPU above 90%", "Free memory below 15%", "CPU below 60%", "Free memory below 2 GiB"]),
    );
    expect(within(pol).getByText("20 GiB")).toBeInTheDocument(); // minimum free disk
    expect(await screen.findByText("8 CPU · 32 GiB")).toBeInTheDocument(); // CI budget
    const reasons = screen.getByRole("region", { name: "Automatic restrictions" });
    expect(await within(reasons).findByText("Low memory")).toBeInTheDocument();
    expect(within(reasons).getByText("Suspend")).toBeInTheDocument();
  });

  it("says that nothing pauses the runners while the automatic suspension is off (KIN-587)", async () => {
    serveNode();
    server.use(http.get("/api/runners/r1/resource-policy", () => json({ ...policy, policy: { ...policy.policy, autoSuspend: false, critical: { ...policy.policy.critical, forceStop: true } } })));
    await renderApp("/machines/r1?tab=limits");
    const pol = await screen.findByRole("region", { name: "Resource policy" });
    expect(await within(pol).findByText("No pause under load")).toBeInTheDocument();
    expect(within(pol).getByText("Never: the pause under load is off")).toBeInTheDocument();
    expect(within(pol).queryByText(/^Any of these/)).not.toBeInTheDocument();
    expect(within(pol).queryByText(/force stop/i)).not.toBeInTheDocument();
  });

  it("speaks Russian", async () => {
    serveNode();
    await renderApp("/machines/r1?tab=work", "ru");
    expect(await screen.findByRole("region", { name: "Фактическое потребление" })).toBeInTheDocument();
    await userEvent.setup().click(await screen.findByRole("tab", { name: "Раннеры GitHub · 1" }));
    const limits = await screen.findByRole("region", { name: "Выделено CI-нагрузкам" });
    await waitFor(() =>
      expect(within(limits).getAllByRole("progressbar").map((b) => (b.getAttribute("aria-valuetext") ?? "").replace(/[\u00a0\u202f]/g, " "))).toContain("16 ГиБ из 32 ГиБ (50 %)"),
    );
  });
});

const preflight = {
  hostname: "ci-node-3", osId: "ubuntu", osVersion: "24.04", osName: "Ubuntu 24.04.1 LTS", kernel: "6.8.0", arch: "x86_64",
  cpuModel: "Intel Xeon", cpuCores: 4, cpuThreads: 8, memTotalKiB: 16 * 1024 * 1024, memAvailableKiB: 12 * 1024 * 1024,
  swapTotalKiB: 0, swapFreeKiB: 0, diskTotalKiB: 200 * 1024 * 1024, diskFreeKiB: 150 * 1024 * 1024, cpuBusyPercent: 3,
  diskBusyPercent: 1, load1: "0.10", load5: "0.20", load15: "0.15", networks: [], systemd: true, apt: true, dockerVersion: "",
  composeVersion: "", cgroupV2: true, containersRunning: 0, managedWorkloads: 0, agentInstalled: false, agentCiWorkloads: false,
  agentEnrolled: false, agentState: "", github: "yes", registry: "yes", missingTools: [],
} as const;
const awaiting: ProvisioningJob = {
  id: "j1", host: "203.0.113.10", port: 22, user: "root", auth: "password", privilege: "root", status: "awaiting_confirmation",
  preflight: { ...preflight, networks: [], missingTools: [] },
  plan: {
    steps: [
      { id: "packages", run: false, reason: "present", dangerous: false },
      { id: "docker", run: true, dangerous: true, packages: ["docker.io"] },
      { id: "runner", run: true, dangerous: false, dockerAccess: "new" },
      { id: "enroll", run: true, dangerous: false },
    ],
    blockers: [],
  },
  log: [], createdAt: "2026-12-07T10:00:00Z", updatedAt: "2026-12-07T10:00:05Z",
};
const scanned: ScannedHostKey = { host: "203.0.113.10", port: 22, keyType: "ssh-ed25519", fingerprint: FP, match: "new" };

describe("add server via SSH", () => {
  it("walks target → host key → sign-in → checks and plan → step-up → install → new server", async () => {
    let started: Record<string, unknown> | undefined;
    let trusted: Record<string, unknown> | undefined;
    let confirmBody: Record<string, unknown> | undefined;
    let confirms = 0;
    let job: ProvisioningJob = { ...awaiting, status: "checking", preflight: undefined, plan: undefined };
    const token: EnrollmentToken = { id: "t1", state: "used", createdAt: "2026-12-07T10:00:00Z", expiresAt: "2026-12-07T10:10:00Z" };
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.post("/api/provisioning/hostkey", () => json(scanned)),
      http.post("/api/provisioning/known-hosts", async ({ request }) => {
        trusted = (await request.json()) as Record<string, unknown>;
        return json({ ...scanned, confirmedAt: "2026-12-07T10:00:00Z" }, 201);
      }),
      http.post("/api/provisioning/jobs", async ({ request }) => {
        started = (await request.json()) as Record<string, unknown>;
        return json(job, 202);
      }),
      http.get("/api/provisioning/jobs/j1", () => {
        const now = job;
        if (job.status === "checking") job = awaiting; // the next poll sees the checks done
        return json(now);
      }),
      http.post("/api/provisioning/jobs/j1/confirm", async ({ request }) => {
        confirms++;
        confirmBody = (await request.json()) as Record<string, unknown>;
        if (confirms === 1) return json({ error: "step_up_required", message: "confirm", scope: "provision:j1", methods: ["password"] }, 403);
        job = { ...awaiting, status: "succeeded", log: ["docker: installed", "runner: started", "enroll: done"], enrollmentTokenId: "t1" };
        return json({ ...awaiting, status: "installing", log: ["docker: installing"] }, 202);
      }),
      http.post("/api/auth/step-up", () => json({ status: "granted", scope: "provision:j1", method: "password", expiresAt: "2026-12-07T10:05:00Z" })),
      http.get("/api/runners/enrollment-tokens", () => json([{ ...token, runnerId: "r9" }])),
    );
    const { container } = await renderApp("/machines/add");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { level: 1, name: "Add machine via SSH" })).toBeInTheDocument();
    const steps = screen.getByRole("list", { name: "Steps" });
    expect(within(steps).getByText("Machine").closest("li")).toHaveAttribute("aria-current", "step");
    await expectAccessible(container);

    // Step 1: validated on submit, focus on the first invalid field.
    await user.click(screen.getByRole("button", { name: "Read host key" }));
    expect(screen.getByLabelText("Address")).toHaveFocus();
    expect(screen.getByLabelText("Address")).toHaveAccessibleDescription(/Enter the machine’s IP address or name/);
    await fill(user, screen.getByLabelText("Address"), "203.0.113.10");
    expect(screen.getByLabelText("Port")).toHaveValue(22);
    await fill(user, screen.getByLabelText("User"), "root");
    await user.click(screen.getByRole("button", { name: "Read host key" }));

    // Step 2: the fingerprint, then trust.
    const key = await screen.findByRole("region", { name: "Check the host key" });
    expect(within(key).getByText(FP)).toBeInTheDocument();
    expect(within(key).getByText("ssh-ed25519")).toBeInTheDocument();
    await expectAccessible(container);
    await user.click(within(key).getByRole("button", { name: "The fingerprint matches — trust this key" }));
    expect(trusted).toEqual({ host: "203.0.113.10", port: 22, keyType: "ssh-ed25519", fingerprint: FP });

    // Step 3: credentials, sent once and dropped from the form.
    const signIn = await screen.findByRole("region", { name: "Sign in to the machine" });
    expect(within(signIn).getByRole("radio", { name: "Password" })).toBeChecked();
    await user.click(within(signIn).getByRole("button", { name: "Check the machine" }));
    expect(within(signIn).getByLabelText("SSH password")).toHaveFocus();
    await fill(user, within(signIn).getByLabelText("SSH password"), "s3cret-pass");
    await expectAccessible(container);
    await user.click(within(signIn).getByRole("button", { name: "Check the machine" }));
    await waitFor(() => expect(started).toBeDefined());
    expect(started).toEqual({ host: "203.0.113.10", port: 22, user: "root", auth: "password", password: "s3cret-pass" });

    // Step 4: checks, then the plan with its system-changing step.
    expect(await screen.findByText("Ubuntu 24.04.1 LTS")).toBeInTheDocument();
    const review = screen.getByRole("region", { name: "Review the plan" });
    expect(within(review).getByRole("heading", { name: "Review the plan" })).toHaveFocus(); // moved to the plan
    expect(screen.queryByDisplayValue("s3cret-pass")).not.toBeInTheDocument();
    const docker = within(review).getByText("Install Docker").closest("li")!;
    expect(within(docker).getByText("Changes the system")).toBeInTheDocument();
    expect(within(docker).getByText("docker.io")).toBeInTheDocument();
    expect(within(review).getByText("Install missing tools").closest("li")).toHaveTextContent("Already in place");
    await expectAccessible(container);
    await user.click(within(review).getByRole("button", { name: "Install" }));
    expect(within(review).getByRole("checkbox", { name: /I allow the system changes/ })).toHaveFocus();
    expect(confirms).toBe(0);
    await user.click(within(review).getByRole("checkbox", { name: /I allow the system changes/ }));
    await user.click(within(review).getByRole("button", { name: "Install" }));
    expect(within(review).getByRole("checkbox", { name: /equivalent to root there/ })).toHaveFocus(); // a consent of its own (KIN-317)
    expect(confirms).toBe(0);
    await user.click(within(review).getByRole("checkbox", { name: /equivalent to root there/ }));
    await user.click(within(review).getByRole("button", { name: "Install" }));

    // Step-up for provision:j1, then the install goes on.
    const stepUp = await screen.findByRole("alertdialog", { name: "Confirm it’s you" });
    expect(stepUp).toHaveAccessibleDescription(/Installing the Kindevai program on a machine over SSH/);
    await fill(user, within(stepUp).getByLabelText("Your password"), "owner-pass");
    await user.click(within(stepUp).getByRole("button", { name: "Confirm with password" }));
    await waitFor(() => expect(confirms).toBe(2));
    expect(confirmBody).toEqual({ confirmDangerous: true, confirmDockerAccess: true });

    // Step 5: the log and the new server.
    const done = await screen.findByRole("region", { name: "Installation" });
    expect(await within(done).findByText("Machine added")).toBeInTheDocument();
    expect(within(done).getByText(/enroll: done/)).toBeInTheDocument();
    expect(await within(done).findByRole("link", { name: "Approve the machine" })).toHaveAttribute("href", "/machines/r9");
    await expectAccessible(container);
  });

  it("stops on a changed host key and offers to forget the old one", async () => {
    let forgot = false;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.post("/api/provisioning/hostkey", () =>
        json<ScannedHostKey>({ ...scanned, match: forgot ? "new" : "mismatch",
          confirmed: { host: scanned.host, port: 22, keyType: "ssh-ed25519", fingerprint: "SHA256:old", confirmedAt: "2026-11-01T10:00:00Z" } }),
      ),
      http.post("/api/provisioning/known-hosts/forget", () => {
        forgot = true;
        return new Response(null, { status: 204 });
      }),
    );
    await renderApp("/machines/add");
    const user = userEvent.setup();
    await fill(user, await screen.findByLabelText("Address"), "203.0.113.10");
    await fill(user, screen.getByLabelText("User"), "root");
    await user.click(screen.getByRole("button", { name: "Read host key" }));
    const key = await screen.findByRole("region", { name: "Check the host key" });
    expect(within(key).getByText(/The host key has changed/)).toBeInTheDocument();
    expect(within(key).getByText("SHA256:old")).toBeInTheDocument();
    expect(within(key).queryByRole("button", { name: /trust this key/ })).not.toBeInTheDocument();
    await user.click(within(key).getByRole("button", { name: "Forget the stored key" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Forget the stored key of 203.0.113.10?" });
    await user.click(within(dialog).getByRole("button", { name: "Forget key" }));
    await waitFor(() => expect(forgot).toBe(true));
    expect(await within(key).findByRole("button", { name: "The fingerprint matches — trust this key" })).toBeInTheDocument();
  });

  it.each([
    ["en", "added", /The Kindevai program already works on 203\.0\.113\.10, without access to Docker/, /equivalent to root: whoever controls the Kindevai program can do anything/, "Install", /I allow the Kindevai program on 203\.0\.113\.10 to use Docker/],
    ["ru", "added", /уже работает программа Kindevai, доступа к Docker у неё нет/, /равносилен правам «root»/, "Установить", /Разрешаю программе Kindevai на 203\.0\.113\.10 пользоваться Docker/],
    ["en", "ci", /already has access to Docker/, /equivalent to root/, "Install", /I allow the Kindevai program on/],
  ] as const)("asks before an existing runner gets access to Docker (KIN-317): %s, %s", async (lang, dockerAccess, what, root, install, consent) => {
    const steps = awaiting.plan!.steps.map((s) =>
      s.id === "runner" ? { ...s, reason: "upgrade_merge", dockerAccess } : { ...s, run: false, dangerous: false, reason: "present", packages: undefined });
    const confirmed: unknown[] = [];
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/provisioning/jobs/j1", () => json({ ...awaiting, plan: { steps, blockers: [] } })),
      http.post("/api/provisioning/jobs/j1/confirm", async ({ request }) => {
        confirmed.push(await request.json());
        return json({ ...awaiting, status: "installing" }, 202);
      }),
    );
    const { container } = await renderApp("/machines/add?job=j1", lang);
    const note = await screen.findByRole("note", { name: lang === "en" ? "Access to Docker" : "Доступ к Docker" });
    expect(note).toHaveTextContent(what);
    expect(note).toHaveTextContent(root);
    await expectAccessible(container);
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: install }));
    expect(screen.getByRole("checkbox", { name: consent })).toHaveFocus();
    expect(screen.getAllByRole("checkbox")).toHaveLength(1); // nothing else changes the system
    expect(confirmed).toEqual([]);
    await user.click(screen.getByRole("checkbox", { name: consent }));
    await user.click(screen.getByRole("button", { name: install }));
    await waitFor(() => expect(confirmed).toEqual([{ confirmDangerous: false, confirmDockerAccess: true }]));
  });

  it("blocks the install while the checks found a blocker, and can cancel", async () => {
    let cancelled = false;
    const blocked: ProvisioningJob = { ...awaiting, plan: { ...awaiting.plan!, blockers: ["unsupported_os"] } };
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/provisioning/jobs/j1", () => json(cancelled ? { ...blocked, status: "cancelled" } : blocked)),
      http.post("/api/provisioning/jobs/j1/cancel", () => {
        cancelled = true;
        return json({ ...blocked, status: "cancelled" });
      }),
    );
    await renderApp("/machines/add?job=j1");
    const review = await screen.findByRole("region", { name: "Review the plan" });
    expect(await within(review).findByText(/Only Ubuntu and Debian are supported/)).toBeInTheDocument();
    expect(within(review).getByRole("button", { name: "Install" })).toBeDisabled();
    // KIN-635: the disabled button is told apart from a broken one.
    expect(within(review).getByRole("button", { name: "Install" })).toHaveAccessibleDescription(/Fix what is listed above/);
    await userEvent.setup().click(within(review).getByRole("button", { name: "Cancel and forget the credentials" }));
    await waitFor(() => expect(cancelled).toBe(true));
    expect(await screen.findByText("Cancelled. The credentials were dropped.")).toBeInTheDocument();
  });

  it("stops waiting for a runner whose enrollment token is gone and offers to check again", async () => {
    let calls = 0;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/provisioning/jobs/j1", () => json({ ...awaiting, status: "succeeded", enrollmentTokenId: "t1", log: ["enroll: done"] })),
      http.get("/api/runners/enrollment-tokens", () => {
        calls++;
        return json([{ id: "t1", state: "revoked", createdAt: "2026-12-07T10:00:00Z", expiresAt: "2026-12-07T10:10:00Z" }]);
      }),
    );
    await renderApp("/machines/add?job=j1");
    const done = await screen.findByRole("region", { name: "Installation" });
    await userEvent.setup().click(await within(done).findByRole("button", { name: "Check again" }));
    await waitFor(() => expect(calls).toBe(2));
    expect(within(done).getByText(/has not connected yet/)).toBeInTheDocument();
  });

  it("explains a failed sign-in and lets the Owner start again", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/provisioning/jobs/j1", () => json({ ...awaiting, status: "failed", plan: undefined, errorCode: "auth_failed", error: "x" })),
    );
    await renderApp("/machines/add?job=j1");
    const done = await screen.findByRole("region", { name: "Installation" });
    expect(await within(done).findByText(/The machine refused the user name or credentials/)).toBeInTheDocument();
    expect(within(done).getByRole("link", { name: "Start again" })).toHaveAttribute("href", "/machines/add");
  });
});
