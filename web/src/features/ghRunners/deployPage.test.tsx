import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter, useNavigate } from "react-router";
import { describe, expect, it } from "vitest";
import { App } from "../../app/App";
import { createQueryClient } from "../../app/queryClient";
import { createI18n } from "../../i18n";
import type { DockerModes, GHRepository, GHRunner, NodeBudget, NodeMetrics, NodePolicy, Runner } from "../../api/types";
import { apiError, heldAnswer, json, owner, server } from "../../test/msw";
import { expectAccessible, fill, renderApp } from "../../test/render";
import { ghRunner } from "./fixtures";
import { defaultPolicy } from "./policy";

const node = (id: string, hostname: string): Runner => ({
  id, status: "approved", fingerprint: "SHA256:x", publicKey: "k", hostname, os: "linux", arch: "amd64", version: "0.1.0",
  enrolledAt: "2026-11-24T10:00:00Z", approvedAt: "2026-11-24T10:00:00Z", disabledAt: null, revokedAt: null,
  lastSeenAt: "2026-12-01T08:59:00Z", projects: [], availability: "online", lastHeartbeatAt: "2026-12-01T08:59:00Z", capabilities: null,
});
const repo = (id: number, fullName: string, over: Partial<GHRepository> = {}): GHRepository => ({
  id, fullName, private: true, archived: false, syncedAt: "2026-12-01T08:57:00Z", ...over,
});
const GiB = 2 ** 30;
const budget: NodeBudget = {
  source: "budget",
  capacity: { cpuMillis: 8000, memoryBytes: 16 * GiB },
  allocated: { cpuMillis: 4000, memoryBytes: 8 * GiB },
  available: { cpuMillis: 4000, memoryBytes: 8 * GiB },
  runners: 2,
};
const policy: NodePolicy = { policy: defaultPolicy(), default: false, budget: { cpuMillis: 8000, memoryBytes: 16 * GiB }, updatedAt: null };
const metrics: NodeMetrics = {
  sampledAt: "2026-12-01T08:59:30Z", receivedAt: "2026-12-01T08:59:31Z", stale: false,
  hardware: { cores: 8, threads: 16, memoryBytes: 32 * GiB, cgroupV2: true },
  metrics: {
    intervalSec: 15, ageSeconds: 1, cpu: { usagePercent: 22, cores: 16 },
    memory: { totalBytes: 32e9, availableBytes: 20e9, swapTotalBytes: 0, swapUsedBytes: 0 },
    workloads: { cpuPercent: 6, memoryBytes: 3e9 }, ai: { cpuPercent: 4, memoryBytes: 2e9 },
  },
  history: [],
};
const modes: DockerModes = {
  nodeId: "n1", criticalApps: false, foreignContainers: 0, protected: false,
  modes: [
    { mode: "dind", available: true, recommended: true, resourceGuarantee: true, securityBoundary: false, trusted: false, needsConfirmation: false, risk: "dind_privileged" },
    { mode: "isolated", available: true, recommended: false, resourceGuarantee: true, securityBoundary: true, trusted: false, needsConfirmation: false, risk: "isolated_no_docker" },
    { mode: "host-socket", available: true, recommended: false, resourceGuarantee: false, securityBoundary: false, trusted: true, needsConfirmation: true, risk: "host_socket_root" },
  ],
};

function serve(opts: { repos?: GHRepository[]; runners?: () => GHRunner[] } = {}) {
  const repos = opts.repos ?? [repo(7, "acme/payments"), repo(8, "acme/web"), repo(9, "acme/site", { private: false })];
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/runners", () => json([node("n1", "build-01")])),
    http.get("/api/runners/:id/metrics", () => json(metrics)),
    http.get("/api/runners/:id/budget", () => json(budget)),
    http.get("/api/runners/:id/resource-policy", () => json(policy)),
    http.get("/api/runners/:id/docker-modes", () => json(modes)),
    http.get("/api/ghrunners", () => json({ runners: opts.runners?.() ?? [] })),
    http.get("/api/github/repositories", ({ request }) => {
      const q = new URL(request.url).searchParams.get("query") ?? "";
      return json({ repositories: repos.filter((r) => r.fullName.includes(q)) });
    }),
  );
}

/** Replaces a slider's value through its number twin (ui/Slider) and leaves it. */
async function refill(user: ReturnType<typeof userEvent.setup>, name: string, text: string) {
  const field = await screen.findByRole("spinbutton", { name: `${name}: exact value` });
  await user.clear(field);
  await fill(user, field, text);
  await user.tab();
}

// jsdom lays nothing out; cmdk scrolls the active option into view.
Element.prototype.scrollIntoView ??= () => {};

type User = ReturnType<typeof userEvent.setup>;

function BrowserBack() {
  const navigate = useNavigate();
  return <button type="button" onClick={() => void navigate(-1)}>browser back</button>;
}

/** renderApp with the browser's Back button beside the app. */
async function renderWithBack(route: string) {
  const i18n = await createI18n({ lng: "en" });
  const client = createQueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <MemoryRouter initialEntries={[route]}>
          <App telegram={null} />
          <BrowserBack />
        </MemoryRouter>
      </I18nextProvider>
    </QueryClientProvider>,
  );
  return client;
}

async function chooseRepo(user: User, name = "acme/payments") {
  await user.click(await screen.findByRole("combobox", { name: "Repository" }));
  await user.click(await screen.findByRole("option", { name: new RegExp(name) }));
}

/** The form filled with what a person decides. */
async function chooseBoth(user: User) {
  await user.selectOptions(await screen.findByRole("combobox", { name: "Machine" }), "n1");
  await chooseRepo(user);
}

const deployButton = (count = 1) => screen.getByRole("button", { name: `Deploy ${count} runner${count === 1 ? "" : "s"}` });
const openAdvanced = async (user: User) => user.click(await screen.findByText("Advanced settings"));
const fold = () => screen.getByText("Advanced settings").closest("details")!;

const DEFAULT_BODY = {
  nodeIds: ["n1"], count: 1, repositoryId: 7, labels: ["self-hosted", "kindevai"], dockerMode: "dind", trustedHostSocket: false,
  cpuMillis: 2000, memoryBytes: 4 * GiB, swapBytes: 0, priority: 50, drainTimeoutSec: 3600,
  confirmOversubscription: false, confirmCriticalApps: false,
};

/** Records what is posted and answers with what `answer` says. */
function posts(answer: (body: Record<string, unknown>, n: number) => Response | Promise<Response> = () => json({ runners: [ghRunner({ id: "r1", nodeId: "n1", repositoryId: 7 })] }, 201)) {
  const bodies: Record<string, unknown>[] = [];
  server.use(
    http.post("/api/ghrunners", async ({ request }) => {
      const b = (await request.json()) as Record<string, unknown>;
      bodies.push(b);
      return answer(b, bodies.length);
    }),
  );
  return bodies;
}

describe("GitHub runner deploy form (KIN-588)", () => {
  it("asks on one page for machine, repository, count, CPU and memory, with the rest folded and summed up (AC 1)", async () => {
    serve();
    const bodies = posts();
    const user = userEvent.setup();
    const { container } = await renderApp("/github-runners/new");
    expect(await screen.findByRole("heading", { level: 1, name: "Deploy GitHub runners" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Continue" })).not.toBeInTheDocument();
    await chooseBoth(user);
    for (const name of ["Number of runners", "CPU per runner", "Memory per runner"]) expect(screen.getByRole("slider", { name })).toBeVisible();
    expect(fold()).not.toHaveAttribute("open");
    expect(screen.getByText("Labels: self-hosted, kindevai. Own Docker (dind). No swap. Priority 50. A stop waits up to 60 min. Machine's schedule.")).toBeVisible();
    await expectAccessible(container);
    await user.click(deployButton());
    await waitFor(() => expect(bodies).toEqual([DEFAULT_BODY]));
  });

  it("says beside the form that the App may not register runners (KIN-589)", async () => {
    serve();
    server.use(http.get("/api/integrations", () => json({ youtrack: null, github: { appId: 42, check: { status: "ok" }, installations: [{ account: "acme", suspended: false, missing: [], runners: false }] } })));
    const user = userEvent.setup();
    await renderApp("/github-runners/new");
    expect(await screen.findByRole("region", { name: "GitHub does not let Kindevai register GitHub runners" })).toHaveTextContent(/in: acme/);
    await chooseRepo(user); // the choice stays
  });

  it("says in plain words what will happen on the machine and on GitHub before the start", async () => {
    serve();
    const user = userEvent.setup();
    await renderApp("/github-runners/new");
    await chooseBoth(user);
    await refill(user, "Number of runners", "2");
    const summary = screen.getByRole("complementary", { name: "What will happen" });
    expect(within(summary).getByText("Docker starts 2 runners on build-01, each limited to 2 CPU and 4 GiB. Each is two containers: the runner and a Docker helper (dind) that share the limit.")).toBeInTheDocument();
    expect(within(summary).getByText(/limits cover every container of a job, but a malicious workflow can escape it/)).toBeInTheDocument();
    expect(within(summary).getByText("2 self-hosted runners appear in acme/payments with the labels self-hosted, kindevai. The repository's files are not changed.")).toBeInTheDocument();
    expect(within(summary).getByText("runs-on: [self-hosted, kindevai]")).toBeInTheDocument();
    expect(within(summary).getByText(/^On: under load/)).toBeInTheDocument();
  });

  it("shows what the runners take and what is left, live (AC 2)", async () => {
    serve();
    const user = userEvent.setup();
    await renderApp("/github-runners/new");
    await chooseBoth(user);
    const cpu = () => screen.getByRole("progressbar", { name: "CPU of the machine's CI capacity" });
    expect(cpu()).toHaveAttribute("aria-valuetext", "6 CPU of 8 CPU (75%)");
    expect(screen.getByText("Left for other runners: 2 CPU, 4 GiB.")).toBeInTheDocument();
    await refill(user, "CPU per runner", "1.5");
    expect(cpu()).toHaveAttribute("aria-valuetext", "5.5 CPU of 8 CPU (69%)");
  });

  it("says why a plan does not fit and what to reduce, then deploys only once confirmed (AC 2)", async () => {
    serve();
    const bodies = posts((b) => (b.confirmOversubscription ? json({ runners: [ghRunner({ id: "r1" })] }, 201) : apiError(409, "oversubscribed")));
    const user = userEvent.setup();
    await renderApp("/github-runners/new");
    await chooseBoth(user);
    await refill(user, "Number of runners", "4");
    const line = (text: string) => screen.getByText((_, el) => el?.tagName === "P" && el.textContent === text);
    expect(line("4 CPU more than is free. Lower the number of runners to 2, or CPU per runner to 1.")).toBeInTheDocument();
    expect(line("8 GiB of memory more than is free. Lower the number of runners to 2, or memory per runner to 2 GiB.")).toBeInTheDocument();
    await user.click(deployButton(4));
    const dialog = await screen.findByRole("alertdialog", { name: "Exceed the machine's CI capacity?" });
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(bodies).toHaveLength(1);
    expect(screen.getByRole("spinbutton", { name: "Number of runners: exact value" })).toHaveValue(4);
    await user.click(deployButton(4));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Deploy anyway" }));
    expect(await screen.findByRole("heading", { level: 2, name: "Deployment" })).toBeInTheDocument();
    expect(bodies.map((b) => b.confirmOversubscription)).toEqual([false, false, true]);
  });

  it("points at the missing choices and focuses the first (AC 4)", async () => {
    serve();
    const bodies = posts();
    const user = userEvent.setup();
    await renderApp("/github-runners/new");
    await screen.findByRole("combobox", { name: "Machine" });
    await user.click(deployButton());
    expect(await screen.findByText("Choose a machine.")).toBeInTheDocument();
    expect(screen.getByText("Choose a repository.")).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("combobox", { name: "Machine" })).toHaveFocus());
    expect(bodies).toHaveLength(0);
  });

  it("opens Advanced on an error inside, also the second time (AC 4, KIN-585)", async () => {
    serve();
    const user = userEvent.setup();
    await renderApp("/github-runners/new");
    await chooseBoth(user);
    await openAdvanced(user);
    await user.clear(screen.getByRole("textbox", { name: "Labels" }));
    await openAdvanced(user);
    await waitFor(() => expect(fold()).not.toHaveAttribute("open"));
    for (let i = 0; i < 2; i++) {
      await user.click(deployButton());
      await waitFor(() => expect(fold()).toHaveAttribute("open"));
      expect(screen.getByText("Enter at least one label.")).toBeInTheDocument();
      await waitFor(() => expect(screen.getByRole("textbox", { name: "Labels" })).toHaveFocus());
      await openAdvanced(user);
      await waitFor(() => expect(fold()).not.toHaveAttribute("open"));
    }
  });

  it("requires the trusted opt-in for the machine's Docker, then a step-up (AC 3)", async () => {
    serve();
    const bodies = posts((_, n) =>
      n === 1 ? json({ error: "step_up_required", message: "confirm", scope: "ghrunners_host_socket:deploy", methods: ["password"] }, 403) : json({ runners: [ghRunner({ id: "r1" })] }, 201));
    server.use(http.post("/api/auth/step-up", () => json({ status: "granted", scope: "ghrunners_host_socket:deploy", method: "password", expiresAt: "2026-12-01T09:05:00Z" })));
    const user = userEvent.setup();
    await renderApp("/github-runners/new");
    await chooseBoth(user);
    await openAdvanced(user);
    await user.click(screen.getByRole("radio", { name: /Machine's Docker/ }));
    expect(screen.getAllByText(/Jobs get root on this machine/).length).toBeGreaterThan(0);
    await openAdvanced(user);
    await user.click(deployButton());
    expect(await screen.findByText("Confirm that you trust the repository, or choose another Docker mode.")).toBeInTheDocument();
    await waitFor(() => expect(fold()).toHaveAttribute("open"));
    expect(bodies).toHaveLength(0);
    await user.click(screen.getByRole("checkbox", { name: /I trust every workflow/ }));
    await user.click(deployButton());
    const step = await screen.findByRole("alertdialog", { name: "Confirm it’s you" });
    await fill(user, within(step).getByLabelText("Your password"), "correct horse battery");
    await user.click(within(step).getByRole("button", { name: "Confirm with password" }));
    await waitFor(() => expect(bodies).toHaveLength(2));
    expect(bodies[1]).toMatchObject({ dockerMode: "host-socket", trustedHostSocket: true });
  });

  // KIN-221 regression: the step-up grant is used up by the request it confirms.
  it("asks about the machine's other applications before the step-up, so one step-up deploys", async () => {
    serve();
    server.use(http.get("/api/runners/:id/docker-modes", () => json({ ...modes, protected: true })));
    let grants = 0;
    let stepUps = 0;
    const bodies = posts((body) => {
      if (grants === 0) return json({ error: "step_up_required", message: "confirm", scope: "ghrunners_host_socket:deploy", methods: ["password"] }, 403);
      grants--;
      if (!body.confirmCriticalApps) return apiError(409, "critical_apps");
      return json({ runners: [ghRunner({ id: "r1" })] }, 201);
    });
    server.use(
      http.post("/api/auth/step-up", () => {
        stepUps++;
        grants++;
        return json({ status: "granted", scope: "ghrunners_host_socket:deploy", method: "password", expiresAt: "2026-12-01T09:05:00Z" });
      }),
    );
    const user = userEvent.setup();
    await renderApp("/github-runners/new");
    await chooseBoth(user);
    await openAdvanced(user);
    await user.click(screen.getByRole("radio", { name: /Machine's Docker/ }));
    await user.click(screen.getByRole("checkbox", { name: /I trust every workflow/ }));
    await user.click(deployButton());
    const critical = await screen.findByRole("alertdialog", { name: "Deploy next to the machine's other applications?" });
    await user.click(within(critical).getByRole("button", { name: "Deploy with the machine's Docker" }));
    const step = await screen.findByRole("alertdialog", { name: "Confirm it’s you" });
    await fill(user, within(step).getByLabelText("Your password"), "correct horse battery");
    await user.click(within(step).getByRole("button", { name: "Confirm with password" }));
    expect(await screen.findByRole("heading", { level: 2, name: "Deployment" })).toBeInTheDocument();
    expect(stepUps).toBe(1);
    expect(bodies.at(-1)).toMatchObject({ confirmCriticalApps: true });
  });

  it("keeps what was typed when the server refuses (AC 4)", async () => {
    serve();
    posts(() => apiError(409, "node_full"));
    const user = userEvent.setup();
    await renderApp("/github-runners/new");
    await chooseBoth(user);
    await refill(user, "Number of runners", "3");
    await user.click(deployButton(3));
    expect(await screen.findByText(/already runs the most runners/)).toBeInTheDocument();
    expect(screen.getByRole("spinbutton", { name: "Number of runners: exact value" })).toHaveValue(3);
    expect(screen.getByRole("combobox", { name: "Repository" })).toHaveTextContent("acme/payments");
  });

  it("keeps what was typed after following a link and coming back", async () => {
    serve();
    const user = userEvent.setup();
    await renderWithBack("/github-runners/new");
    await chooseBoth(user);
    await refill(user, "Number of runners", "3");
    await user.click(screen.getByRole("link", { name: "Change the machine's policy" }));
    await waitFor(() => expect(screen.queryByRole("heading", { level: 1, name: "Deploy GitHub runners" })).not.toBeInTheDocument());
    await user.click(screen.getByRole("button", { name: "browser back" }));
    expect(await screen.findByRole("spinbutton", { name: "Number of runners: exact value" })).toHaveValue(3);
  });

  it("sends one request on a double click", async () => {
    serve();
    let release = () => {};
    const gate = new Promise<void>((r) => (release = r));
    const bodies = posts(async () => {
      await gate;
      return json({ runners: [ghRunner({ id: "r1" })] }, 201);
    });
    const user = userEvent.setup();
    await renderApp("/github-runners/new");
    await chooseBoth(user);
    await user.dblClick(deployButton());
    await waitFor(() => expect(bodies).toHaveLength(1));
    release();
    expect(await screen.findByRole("heading", { level: 2, name: "Deployment" })).toBeInTheDocument();
    expect(bodies).toHaveLength(1);
  });

  it("says on a new runner that the App is suspended, not that the repository is gone (KIN-619)", async () => {
    const cut = ghRunner({ id: "r1", nodeId: "n1", repositoryId: 7, actual: "failed", reason: "repo_unavailable", installationSuspended: true });
    serve({ runners: () => [cut] });
    posts();
    const user = userEvent.setup();
    await renderApp("/github-runners/new");
    await chooseBoth(user);
    await user.click(deployButton());
    expect(await screen.findByText("App suspended")).toBeInTheDocument();
    expect(screen.queryByText("Repository unavailable")).not.toBeInTheDocument();
  });

  it("finds the runners a lost answer created instead of offering to deploy again", async () => {
    let listed: GHRunner[] = [ghRunner({ id: "old", nodeId: "n1", repositoryId: 7 })];
    serve({ runners: () => listed });
    const bodies = posts(() => {
      listed = [...listed, ghRunner({ id: "r1", nodeId: "n1", repositoryId: 7, name: "kdv-new" })];
      return HttpResponse.error();
    });
    const user = userEvent.setup();
    await renderApp("/github-runners/new");
    await chooseBoth(user);
    await user.click(deployButton());
    expect(await screen.findByText("The answer was lost, but the runners were created. They are listed below.")).toBeInTheDocument();
    expect(await screen.findByRole("link", { name: "kdv-new" })).toBeInTheDocument();
    expect(bodies).toHaveLength(1);
  });

  it("says nothing was created after a lost answer with no new runners, and allows another try", async () => {
    serve();
    const bodies = posts((_, n) => (n === 1 ? HttpResponse.error() : json({ runners: [ghRunner({ id: "r1" })] }, 201)));
    const user = userEvent.setup();
    await renderApp("/github-runners/new");
    await chooseBoth(user);
    await user.click(deployButton());
    expect(await screen.findByText(/No new runners appeared/)).toBeInTheDocument();
    await user.click(deployButton());
    expect(await screen.findByRole("heading", { level: 2, name: "Deployment" })).toBeInTheDocument();
    expect(bodies).toHaveLength(2);
  });

  it("does not offer to deploy again while it cannot tell what was created", async () => {
    let down = false;
    serve();
    server.use(http.get("/api/ghrunners", () => (down ? HttpResponse.error() : json({ runners: [] }))));
    const bodies = posts(() => {
      down = true;
      return HttpResponse.error();
    });
    const user = userEvent.setup();
    await renderApp("/github-runners/new");
    await chooseBoth(user);
    await user.click(deployButton());
    const check = await screen.findByRole("button", { name: "Check what was created" });
    expect(screen.queryByRole("button", { name: "Deploy 1 runner" })).not.toBeInTheDocument();
    down = false;
    await user.click(check);
    expect(await screen.findByText(/No new runners appeared/)).toBeInTheDocument();
    expect(deployButton()).toBeEnabled();
    expect(bodies).toHaveLength(1);
  });

  it("follows the registration and readiness of the new runners on the same page (AC 5)", async () => {
    const created = [ghRunner({ id: "r1", name: "kdv-build-01-r1", actual: "starting", registration: "pending", usage: undefined })];
    let listed: GHRunner[] = [];
    serve({ runners: () => listed });
    posts(() => {
      listed = created;
      return json({ runners: created }, 201);
    });
    const user = userEvent.setup();
    const { container } = await renderApp("/github-runners/new?server=n1");
    await chooseRepo(user);
    await user.click(deployButton());
    expect(await screen.findByText(/0 of 1 runner ready/)).toBeInTheDocument();
    listed = created.map((r) => ({ ...r, actual: "idle" as const, registration: "registered" as const }));
    expect(await screen.findByText("The runner is online and registered on GitHub.", {}, { timeout: 8000 })).toBeInTheDocument();
    // KIN-573: each step's state is an icon with its words beside it, not a typed symbol.
    const item = screen.getByText("Ready for jobs").closest("li")!;
    expect(item.querySelector(".gh-check-icon svg")).toHaveAttribute("aria-hidden", "true");
    expect(item.textContent).toBe("Ready for jobsdone");
    await expectAccessible(container);
  });

  it("tells a member why they cannot deploy", async () => {
    serve();
    server.use(http.get("/api/auth/me", () => json({ ...owner, role: "member" })));
    await renderApp("/github-runners/new");
    expect(await screen.findByText("Only for the Owner")).toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: "Machine" })).not.toBeInTheDocument();
  });

  it("says when what is free is not known or not limited", async () => {
    serve();
    let refused = true;
    let calls = 0;
    server.use(http.get("/api/runners/:id/budget", () => (calls++, refused ? apiError(403, "forbidden") : json({ ...budget, capacity: { cpuMillis: 0, memoryBytes: 0 } }))));
    const user = userEvent.setup();
    await renderApp("/github-runners/new?server=n1");
    const retry = (await screen.findAllByRole("button", { name: "Try again" }))[0]!;
    expect(calls).toBeLessThan(4); // asks again only when told to
    refused = false;
    await user.click(retry);
    expect(await screen.findByText("No limit for runners on this machine")).toBeInTheDocument();
  });

  it("explains what the GitHub App needs when it reaches no repository", async () => {
    serve({ repos: [] });
    let refreshed = 0;
    server.use(
      http.post("/api/github/repositories/refresh", () => {
        refreshed++;
        return json({ status: "queued" }, 202);
      }),
    );
    const user = userEvent.setup();
    const { container } = await renderApp("/github-runners/new?server=n1");
    expect(await screen.findByText("The GitHub App reaches no repositories yet.")).toBeInTheDocument();
    expect(screen.getByText(/«Administration: Read and write»/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open GitHub settings" })).toHaveAttribute("href", "/integrations");
    await expectAccessible(container);
    await user.click(screen.getByRole("button", { name: "Sync with GitHub" }));
    await waitFor(() => expect(refreshed).toBe(1));
    expect(await screen.findByText(/Sync requested/)).toBeInTheDocument();
  });

  it("offers only private repositories and says what is hidden", async () => {
    serve();
    const user = userEvent.setup();
    await renderApp("/github-runners/new");
    await user.click(await screen.findByRole("combobox", { name: "Repository" }));
    expect(await screen.findByRole("option", { name: /acme\/payments/ })).toBeInTheDocument();
    expect(screen.queryByRole("option", { name: /acme\/site/ })).not.toBeInTheDocument();
    await user.keyboard("{Escape}");
    expect(screen.getByText(/1 public or archived repository is hidden/)).toBeInTheDocument();
  });

  it("shows the form in Russian", async () => {
    serve();
    const { container } = await renderApp("/github-runners/new", "ru");
    expect(await screen.findByRole("heading", { level: 1, name: "Развернуть раннеры GitHub" })).toBeInTheDocument();
    expect(await screen.findByRole("link", { name: "Добавить машину" })).toHaveAttribute("href", "/machines/add");
    await expectAccessible(container);
  });

  // Leaving the page does not stop the request: what it did is there on the way back, and it is not offered twice.
  async function leaveDuringPost(user: User, answer: () => Response) {
    let release = () => {};
    const gate = new Promise<void>((r) => (release = r));
    const bodies = posts(async () => {
      await gate;
      return answer();
    });
    await chooseBoth(user);
    await user.click(deployButton());
    await waitFor(() => expect(bodies).toHaveLength(1));
    await user.click(screen.getByRole("link", { name: "Change the machine's policy" }));
    await waitFor(() => expect(screen.queryByRole("heading", { level: 1, name: "Deploy GitHub runners" })).not.toBeInTheDocument());
    return { bodies, release: () => release() };
  }

  it("shows the running start on the way back and then the deployment", async () => {
    serve();
    const user = userEvent.setup();
    await renderWithBack("/github-runners/new");
    const { bodies, release } = await leaveDuringPost(user, () => json({ runners: [ghRunner({ id: "r1" })] }, 201));
    await user.click(screen.getByRole("button", { name: "browser back" }));
    const button = await screen.findByRole("button", { name: /Deploying/ });
    await user.click(button);
    release();
    expect(await screen.findByRole("heading", { level: 2, name: "Deployment" })).toBeInTheDocument();
    expect(bodies).toHaveLength(1);
  });

  it("shows a deployment that finished while the page was left, once", async () => {
    serve();
    const user = userEvent.setup();
    await renderWithBack("/github-runners/new");
    const { bodies, release } = await leaveDuringPost(user, () => json({ runners: [ghRunner({ id: "r1" })] }, 201));
    release();
    await new Promise((r) => setTimeout(r, 50));
    await user.click(screen.getByRole("button", { name: "browser back" }));
    expect(await screen.findByRole("heading", { level: 2, name: "Deployment" })).toBeInTheDocument();
    expect(bodies).toHaveLength(1);
    // Seen: the next visit is a new, empty form.
    await user.click(within(screen.getByRole("main")).getAllByRole("link", { name: "GitHub runners" })[0]!);
    await waitFor(() => expect(screen.queryByRole("heading", { level: 2, name: "Deployment" })).not.toBeInTheDocument());
    await user.click(screen.getByRole("button", { name: "browser back" }));
    expect(await screen.findByRole("spinbutton", { name: "Number of runners: exact value" })).toHaveValue(1);
  });

  it("shows a refusal that arrived while the page was left", async () => {
    serve();
    const user = userEvent.setup();
    await renderWithBack("/github-runners/new");
    const { release } = await leaveDuringPost(user, () => apiError(409, "node_full"));
    release();
    await new Promise((r) => setTimeout(r, 50));
    await user.click(screen.getByRole("button", { name: "browser back" }));
    expect(await screen.findByText(/already runs the most runners/)).toBeInTheDocument();
  });

  // KIN-631: the form waits for its first reads, and there is nothing to focus before it.
  it("focuses the field of a refusal that arrived while the page was left once the form is there", async () => {
    serve();
    const user = userEvent.setup();
    const client = await renderWithBack("/github-runners/new");
    const { release } = await leaveDuringPost(user, () => apiError(409, "node_full"));
    release();
    await new Promise((r) => setTimeout(r, 50));
    client.removeQueries({ queryKey: ["github", "repositories"] }); // away for longer than the cache keeps them
    const late = heldAnswer();
    server.use(http.get("/api/github/repositories", async () => {
      await late.opened();
      return json({ repositories: [repo(7, "acme/payments")] });
    }));
    await user.click(screen.getByRole("button", { name: "browser back" }));
    expect(screen.queryByRole("button", { name: /^Deploy/ })).toBeNull();
    late.open();
    await screen.findByRole("button", { name: /^Deploy/ });
    await waitFor(() => expect(screen.getByRole("slider", { name: "Number of runners" })).toHaveFocus());
  });

  it("asks to check a lost answer that could not be checked while the page was left", async () => {
    let down = false;
    serve();
    server.use(http.get("/api/ghrunners", () => (down ? apiError(502, "internal") : json({ runners: [] }))));
    const user = userEvent.setup();
    await renderWithBack("/github-runners/new");
    const { bodies, release } = await leaveDuringPost(user, () => apiError(502, "internal"));
    down = true;
    release();
    await new Promise((r) => setTimeout(r, 50));
    await user.click(screen.getByRole("button", { name: "browser back" }));
    expect(await screen.findByRole("button", { name: "Check what was created" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Deploy 1 runner" })).not.toBeInTheDocument();
    expect(bodies).toHaveLength(1);
  });

  it("does not send a chosen repository that turned public or out of reach", async () => {
    let repos = [repo(7, "acme/payments"), repo(8, "acme/web")];
    serve();
    server.use(http.get("/api/github/repositories", () => json({ repositories: repos })));
    const bodies = posts();
    const user = userEvent.setup();
    await renderWithBack("/github-runners/new");
    await chooseBoth(user);
    repos = [repo(7, "acme/payments", { private: false }), repo(8, "acme/web")];
    await user.click(screen.getByRole("button", { name: "Sync with GitHub" }));
    server.use(http.post("/api/github/repositories/refresh", () => json({ status: "queued" }, 202)));
    await user.click(screen.getByRole("button", { name: "Sync with GitHub" }));
    await waitFor(() => expect(screen.getByRole("combobox", { name: "Repository" })).not.toHaveTextContent("acme/payments"));
    await user.click(deployButton());
    expect(await screen.findByText("Choose a repository.")).toBeInTheDocument();
    expect(bodies).toHaveLength(0);
  });

  it.each([
    ["public_repository_dind", /turned public/, "Repository"],
    ["repo_unavailable", /not available to the GitHub App/, "Repository"],
    ["workloads_unsupported", /does not run CI workloads/, null],
  ])("puts the refusal %s where it can be fixed", async (code, message, field) => {
    serve();
    posts(() => apiError(409, code));
    const user = userEvent.setup();
    await renderApp("/github-runners/new");
    await chooseBoth(user);
    await user.click(deployButton());
    expect((await screen.findAllByText(message)).length).toBeGreaterThan(0);
    await waitFor(() => expect(field ? document.activeElement === screen.getByRole("combobox", { name: field }) : fold().open).toBe(true));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  });

  it("never shows a raw field name of a refused value", async () => {
    serve();
    posts(() => json({ error: "validation", message: "resources", field: "spec" }, 422));
    const user = userEvent.setup();
    await renderApp("/github-runners/new");
    await chooseBoth(user);
    await user.click(deployButton());
    expect(await screen.findByText(/The server did not accept the settings/)).toBeInTheDocument();
    expect(screen.queryByText(/\(spec\)/)).not.toBeInTheDocument();
  });

  it("forgets the trust in a repository when the repository or the machine changes", async () => {
    serve();
    server.use(http.get("/api/runners", () => json([node("n1", "build-01"), node("n2", "build-02")])));
    const user = userEvent.setup();
    await renderApp("/github-runners/new");
    await chooseBoth(user);
    await openAdvanced(user);
    await user.click(screen.getByRole("radio", { name: /Machine's Docker/ }));
    const trust = () => screen.getByRole("checkbox", { name: /I trust every workflow/ });
    await user.click(trust());
    await chooseRepo(user, "acme/web");
    expect(trust()).not.toBeChecked();
    await user.click(trust());
    await user.selectOptions(screen.getByRole("combobox", { name: "Machine" }), "n2");
    expect(trust()).not.toBeChecked();
  });

  it("warns in the review of a closed schedule window and a mode the machine cannot run", async () => {
    serve();
    server.use(
      http.get("/api/runners/:id/schedule", () => json({ schedule: { timezone: "UTC", windows: [] }, onBoot: "respect_policy" })),
      http.get("/api/runners/:id/docker-modes", () => json({ ...modes, modes: modes.modes.map((m) => ({ ...m, available: m.mode !== "dind" })) })),
    );
    const user = userEvent.setup();
    await renderApp("/github-runners/new");
    await chooseBoth(user);
    const summary = screen.getByRole("complementary", { name: "What will happen" });
    expect(await within(summary).findByText(/schedule has no windows/)).toBeInTheDocument();
    expect(within(summary).getByText(/Own Docker \(dind\) is not available on this machine/)).toBeInTheDocument();
  });

  it("reads the machine's free room again after the start", async () => {
    serve();
    let reads = 0;
    server.use(http.get("/api/runners/:id/budget", () => (reads++, json(budget))));
    posts(() => apiError(409, "node_full"));
    const user = userEvent.setup();
    await renderApp("/github-runners/new");
    await chooseBoth(user);
    const before = reads;
    await user.click(deployButton());
    await waitFor(() => expect(reads).toBeGreaterThan(before));
  });

  it.each([
    ["the pause is off", { autoSuspend: false }, /^Off: runners are never suspended/],
    ["the return is by hand", { autoResume: false }, /^On, but resuming is manual/],
    ["the pause is on", {}, /^On: under load/],
  ])("tells the truth about the protection when %s (KIN-587 review)", async (_, change, text) => {
    serve();
    server.use(http.get("/api/runners/:id/resource-policy", () => json({ ...policy, policy: { ...defaultPolicy(), ...change } })));
    await renderApp("/github-runners/new?server=n1");
    expect(await screen.findByText(text)).toBeInTheDocument();
  });
});

describe("Deploy form: accounts that give the GitHub App nothing (KIN-621)", () => {
  const answer = (repositories: unknown[], installations: unknown[]) =>
    server.use(http.get("/api/github/repositories", () => json({ repositories, installations })));

  it("says which accounts are refused and why, not to install the App, when nothing can be read", async () => {
    serve({ repos: [] });
    answer([], [{ account: "acme", reason: "ip_allow_list" }, { account: "beta", reason: "suspended" }]);
    const { container } = await renderApp("/github-runners/new?server=n1");
    expect(await screen.findByText(/IP allow list of acme/)).toBeInTheDocument();
    expect(screen.getByText(/adds this server's public IP address/)).toBeInTheDocument();
    expect(screen.getByText(/beta has suspended the GitHub App/)).toBeInTheDocument();
    expect(screen.queryByText("The GitHub App reaches no repositories yet.")).not.toBeInTheDocument();
    await expectAccessible(container);
  });

  it("puts the note after the start button while another repository can be chosen, above it when none can (KIN-631)", async () => {
    serve();
    const beta = [{ account: "beta", reason: "suspended" }];
    const after = (note: HTMLElement) => !!(deployButton().compareDocumentPosition(note) & Node.DOCUMENT_POSITION_FOLLOWING);
    answer([repo(7, "acme/payments")], beta);
    const { unmount } = await renderApp("/github-runners/new?server=n1");
    expect(after(await screen.findByText(/beta has suspended the GitHub App/))).toBe(true);
    unmount();
    answer([{ ...repo(8, "beta/web"), blocked: "suspended" }], beta);
    await renderApp("/github-runners/new?server=n1");
    expect(after(await screen.findByText(/beta has suspended the GitHub App/))).toBe(false);
  });

  it("leads from under the picker to the note, and only when accounts are refused (KIN-631)", async () => {
    serve();
    const user = userEvent.setup();
    answer([repo(7, "acme/payments")], []);
    const { unmount } = await renderApp("/github-runners/new?server=n1");
    await screen.findByRole("button", { name: /^Deploy/ });
    expect(screen.queryByText(/GitHub gives no access/)).toBeNull();
    unmount();
    answer([repo(7, "acme/payments")], [{ account: "acme", reason: "ip_allow_list" }, { account: "beta", reason: "suspended" }]);
    const { container } = await renderApp("/github-runners/new?server=n1");
    await screen.findByRole("button", { name: /^Deploy/ });
    await user.click(screen.getByRole("link", { name: "GitHub gives no access to 2 accounts" })); // there with the form
    const note = screen.getByRole("region", { name: "GitHub gives no access to 2 accounts" });
    expect(note).toHaveFocus();
    expect(within(note).getByText(/beta has suspended the GitHub App/)).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("opens the form with the note about the accounts, not before it (KIN-631)", async () => {
    serve();
    const late = heldAnswer();
    server.use(http.get("/api/github/repositories", async () => {
      await late.opened();
      return json({ repositories: [repo(7, "acme/payments")], installations: [{ account: "beta", reason: "suspended" }] });
    }));
    await renderApp("/github-runners/new?server=n1");
    await waitFor(() => expect(late.asked()).toBe(true));
    expect(screen.queryByRole("button", { name: /^Deploy/ })).toBeNull();
    late.open();
    expect(await screen.findByRole("button", { name: /^Deploy/ })).toBeInTheDocument();
    expect(screen.getByText("beta has suspended the GitHub App.")).toBeInTheDocument();
  });

  it("marks a refused repository, which cannot be chosen, beside the ones that work", async () => {
    serve();
    answer([repo(7, "acme/payments"), { ...repo(8, "beta/web"), blocked: "forbidden" }], [{ account: "beta", reason: "forbidden" }]);
    const user = userEvent.setup();
    await renderApp("/github-runners/new?server=n1");
    expect(await screen.findByText(/GitHub refuses the App access to beta/)).toBeInTheDocument();
    await user.click(screen.getByRole("combobox", { name: "Repository" }));
    const refused = screen.getByRole("option", { name: /beta\/web/ });
    expect(refused).toHaveTextContent("No GitHub access");
    expect(refused).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByRole("option", { name: /acme\/payments/ })).not.toHaveAttribute("aria-disabled", "true");
  });
});

