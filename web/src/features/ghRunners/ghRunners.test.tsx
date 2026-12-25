import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { GHRunner, GovernorDecision, NodePolicy, Runner } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, fullText, renderApp } from "../../test/render";
import { ghRunner } from "./fixtures";

const node = (id: string, hostname: string): Runner => ({
  id, status: "approved", fingerprint: "SHA256:x", publicKey: "k", hostname, os: "linux", arch: "amd64", version: "0.1.0",
  enrolledAt: "2026-11-24T10:00:00Z", approvedAt: "2026-11-24T10:00:00Z", disabledAt: null, revokedAt: null,
  lastSeenAt: "2026-12-01T08:59:00Z", projects: [], availability: "online", lastHeartbeatAt: "2026-12-01T08:59:00Z", capabilities: null,
});

const idle = ghRunner({ id: "g1", name: "kdv-build01-a", nodeId: "n1" });
const busy = ghRunner({ id: "g2", name: "kdv-build01-b", nodeId: "n1", actual: "busy" });
const suspended = ghRunner({
  id: "g3", name: "kdv-build02-c", nodeId: "n2", repository: "acme/web", actual: "suspended", reason: "memory_pressure",
  reasonDetail: "MemAvailable 9%", usage: undefined,
});
const policy: NodePolicy = {
  policy: {
    enabled: true, checkIntervalSec: 15, cooldownSec: 300, autoSuspend: true, autoResume: true,
    suspend: { cpuAbovePercent: 85, memoryAvailableBelowPercent: 15, minAvailableMemoryBytes: 0, psiMemorySomeAvg60: 0, psiIoFullAvg60: 0, sustainedSec: 120 },
    critical: { memoryAvailableBelowPercent: 5, minAvailableMemoryBytes: 0, forceStop: false },
    recovery: { cpuBelowPercent: 50, memoryAvailableAbovePercent: 30, sustainedSec: 300, startupIntervalSec: 60 },
    disk: { minFreeBytes: 10 * 2 ** 30 },
  },
  default: true, budget: { cpuMillis: 0, memoryBytes: 0 }, updatedAt: null,
};
const decisions: GovernorDecision[] = [
  { id: "d2", runnerId: "g3", at: "2026-12-01T08:40:00Z", action: "suspend", reason: "memory_pressure", detail: "available 9% < 15%", receivedAt: "2026-12-01T08:40:01Z" },
  { id: "d1", at: "2026-12-01T08:00:00Z", action: "skip", reason: "unknown_metrics", receivedAt: "2026-12-01T08:00:01Z" },
];

function serve(runners: GHRunner[] = [idle, busy, suspended]) {
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/runners", () => json([node("n1", "build-01"), node("n2", "build-02")])),
    http.get("/api/ghrunners", () => json({ runners })),
    http.get("/api/ghrunners/:id", ({ params }) => {
      const r = runners.find((x) => x.id === params.id);
      return r ? json(r) : apiError(404, "not_found");
    }),
    http.get("/api/ghrunners/:id/logs", () => json({ pending: false, data: "", truncated: false, at: null })),
    http.get("/api/runners/:id/resource-policy", () => json(policy)),
    http.get("/api/runners/:id/governor-decisions", () => json({ decisions })),
  );
}

describe("GitHub runners list", () => {
  it("lists runners with state, limits vs usage, reason and how it resumes, and filters by server, repository and state", async () => {
    serve();
    const user = userEvent.setup();
    const { container } = await renderApp("/github-runners");
    expect(await screen.findByRole("heading", { level: 1, name: "GitHub runners" })).toBeInTheDocument();
    const row = (await screen.findByRole("link", { name: "kdv-build02-c" })).closest("tr")!;
    expect(within(row).getByText(fullText("acme/web"))).toBeInTheDocument();
    expect(within(row).getByText(fullText("build-02"))).toBeInTheDocument();
    expect(within(row).getByText("Suspended")).toBeInTheDocument();
    expect(within(row).getByText("Low memory")).toBeInTheDocument();
    expect(within(row).getByText("Usage not reported")).toBeInTheDocument();
    // What brings it back, what is wanted and GitHub's side open under the row.
    expect(screen.queryByText("Resumes by itself once the machine's load is back to normal.")).not.toBeInTheDocument();
    await user.click(within(row).getByRole("button", { name: /Details: kdv-build02-c/ }));
    const more = within(row.nextElementSibling as HTMLElement);
    expect(more.getByText("Resumes by itself once the machine's load is back to normal.")).toBeInTheDocument();
    expect(more.getByText("Should run")).toBeInTheDocument();
    expect(more.getByText("Registered")).toBeInTheDocument();
    expect(more.getByText("self-hosted")).toBeInTheDocument();
    const idleRow = screen.getByRole("link", { name: "kdv-build01-a" }).closest("tr")!;
    expect(within(idleRow).getByText("Limit 2 CPU · 4 GiB")).toBeInTheDocument();
    expect(within(idleRow).getByText("Memory: 0.5 GiB of 4 GiB")).toBeInTheDocument();
    await user.click(within(idleRow).getByRole("button", { name: /Details: kdv-build01-a/ }));
    expect(screen.getByText("3.5% of the machine")).toBeInTheDocument();
    await expectAccessible(container);

    await user.selectOptions(screen.getByLabelText("Machine"), "n1");
    expect(screen.queryByRole("link", { name: "kdv-build02-c" })).not.toBeInTheDocument();
    expect(screen.getByText("2 runners shown of 3")).toBeInTheDocument();
    await user.selectOptions(screen.getByLabelText("State"), "busy");
    expect(screen.queryByRole("link", { name: "kdv-build01-a" })).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "kdv-build01-b" })).toBeInTheDocument();
    await user.selectOptions(screen.getByLabelText("Repository"), "acme/web");
    expect(screen.getByText("No runner matches these filters.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Clear filters" }));
    expect(screen.getByRole("link", { name: "kdv-build02-c" })).toBeInTheDocument();
  });

  it("keeps the whole name in the link and the id apart from the part that may be cut (KIN-276)", async () => {
    serve([ghRunner({ id: "g1", name: "kdv-0193c5a27b41-abcdefgh23456789" })]);
    await renderApp("/github-runners");
    const link = await screen.findByRole("link", { name: "kdv-0193c5a27b41-abcdefgh23456789" });
    expect(link).toHaveTextContent("kdv-0193c5a27b41-abcdefgh23456789");
    expect(link.querySelector(".gh-name-id")).toHaveTextContent("-abcdefgh23456789");
  });

  it("says why a runner of a repository that became public does not run, not \"Other reason\"", async () => {
    serve([ghRunner({ id: "g1", name: "kdv-build01-a", actual: "disabled", desired: "disabled", reason: "public_repository" })]);
    await renderApp("/github-runners");
    expect(await screen.findByText("Repository became public (host socket disabled)")).toBeInTheDocument();
    // What to do about it is in view without opening anything.
    expect(screen.getByText(/^Make the repository private again and start the runner/)).toBeVisible();
  });

  it("keeps the reason in view while an operation runs", async () => {
    serve([ghRunner({ id: "g1", name: "kdv-build01-a", actual: "suspended", reason: "memory_pressure", operation: { id: "o", op: "restart", since: "2026-12-01T08:58:00Z" } })]);
    await renderApp("/github-runners");
    expect(await screen.findByText("Operation running: Restarting")).toBeInTheDocument();
    expect(screen.getByText("Low memory")).toBeInTheDocument();
  });

  it("sends a bulk action once however often it is pressed", async () => {
    serve();
    let posts = 0;
    let answer = () => {};
    server.use(
      http.post("/api/ghrunners/bulk", async () => {
        posts++;
        await new Promise<void>((resolve) => (answer = resolve));
        return json({ results: [{ id: "g1" }] });
      }),
    );
    const user = userEvent.setup();
    await renderApp("/github-runners");
    await user.click(await screen.findByRole("checkbox", { name: "Select kdv-build01-a" }));
    // A double click on the bar only opens the question.
    await user.dblClick(screen.getByRole("button", { name: "Remove selected" }));
    expect(posts).toBe(0);
    await user.dblClick(within(screen.getByRole("alertdialog", { name: "Remove 1 runner?" })).getByRole("button", { name: "Remove selected" }));
    await waitFor(() => expect(posts).toBe(1));
    answer();
    await expectStatus("1 runner: request sent.");
    expect(posts).toBe(1);
  });

  it("shows the bulk actions, removal among them, only while runners are selected, and gives the focus back (KIN-276)", async () => {
    serve();
    const user = userEvent.setup();
    await renderApp("/github-runners");
    const box = await screen.findByRole("checkbox", { name: "Select kdv-build01-a" });
    const bar = () => screen.queryByRole("group", { name: "Actions on the selected runners" });
    expect(bar()).not.toBeInTheDocument();
    await user.click(box);
    for (const name of ["Start selected", "Stop selected", "Force-stop selected", "Remove selected"]) {
      expect(within(bar()!).getByRole("button", { name })).toBeVisible();
    }
    await user.click(within(bar()!).getByRole("button", { name: "Clear selection" }));
    expect(bar()).not.toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "Select all shown" })).toHaveFocus();
  });

  it("stops the selected runners after a confirmation and reports runners it could not reach", async () => {
    serve();
    const bodies: unknown[] = [];
    server.use(
      http.post("/api/ghrunners/bulk", async ({ request }) => {
        bodies.push(await request.json());
        return json({ results: [{ id: "g1" }, { id: "g2", error: "operation_in_progress" }] });
      }),
    );
    const user = userEvent.setup();
    const { container } = await renderApp("/github-runners");
    await user.click(await screen.findByRole("checkbox", { name: "Select kdv-build01-a" }));
    await user.click(screen.getByRole("checkbox", { name: "Select kdv-build01-b" }));
    expect(screen.getByText("2 selected")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Stop selected" }));
    const dialog = screen.getByRole("alertdialog", { name: "Stop 2 runners?" });
    expect(within(dialog).getByText(fullText("kdv-build01-a"))).toBeInTheDocument();
    await expectAccessible(container);
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(bodies).toEqual([]);

    await user.click(screen.getByRole("button", { name: "Stop selected" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Stop selected" }));
    await waitFor(() => expect(bodies).toEqual([{ ids: ["g1", "g2"], op: "stop" }]));
    expect(await screen.findByText(/kdv-build01-b: another operation is running/)).toBeInTheDocument();
    await expectStatus("1 runner: request sent.");
  });

  it("keeps only the runners it could not reach selected after a bulk stop", async () => {
    serve();
    server.use(http.post("/api/ghrunners/bulk", () => json({ results: [{ id: "g1" }, { id: "g2", error: "invalid_state" }] })));
    const user = userEvent.setup();
    await renderApp("/github-runners");
    await user.click(await screen.findByRole("checkbox", { name: "Select kdv-build01-a" }));
    await user.click(screen.getByRole("checkbox", { name: "Select kdv-build01-b" }));
    await user.click(screen.getByRole("button", { name: "Stop selected" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Stop selected" }));
    expect(await screen.findByText(/kdv-build01-b: not possible in its state/)).toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "Select kdv-build01-a" })).not.toBeChecked();
    expect(screen.getByRole("checkbox", { name: "Select kdv-build01-b" })).toBeChecked();
    expect(screen.getByText("1 selected")).toBeInTheDocument();
  });

  it("starts the selected runners after a confirmation; select all picks the shown ones", async () => {
    serve();
    const bodies: unknown[] = [];
    server.use(
      http.post("/api/ghrunners/bulk", async ({ request }) => {
        bodies.push(await request.json());
        return json({ results: [{ id: "g3" }] });
      }),
    );
    const user = userEvent.setup();
    await renderApp("/github-runners?server=n2");
    await user.click(await screen.findByRole("checkbox", { name: "Select all shown" }));
    expect(screen.getByText("1 selected")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Start selected" }));
    await user.click(within(screen.getByRole("alertdialog", { name: "Start 1 runner?" })).getByRole("button", { name: "Start selected" }));
    await waitFor(() => expect(bodies).toEqual([{ ids: ["g3"], op: "start" }]));
  });

  it("shows an empty state without runners and an error with retry", async () => {
    serve([]);
    await renderApp("/github-runners");
    expect(await screen.findByText("No GitHub runners yet")).toBeInTheDocument();
    server.use(http.get("/api/ghrunners", () => apiError(500, "internal")));
    await renderApp("/github-runners");
    expect((await screen.findAllByRole("button", { name: "Try again" })).length).toBeGreaterThan(0);
  });
});

/** KIN-623: the rare and destructive actions of a runner are in the "…" menu. */
async function menuAction(user: ReturnType<typeof userEvent.setup>, runner: string, item: string) {
  await user.click(await screen.findByRole("button", { name: `More actions for ${runner}` }));
  await user.click(screen.getByRole("menuitem", { name: item }));
}
/** The question an action asks, answered with yes. */
const agree = (user: ReturnType<typeof userEvent.setup>, title: string, action: string) =>
  user.click(within(screen.getByRole("alertdialog", { name: title })).getByRole("button", { name: action }));

describe("GitHub runner page", () => {
  it("explains why a suspended runner stopped and the recovery conditions, with the governor's decisions", async () => {
    serve();
    const { container } = await renderApp("/github-runners/g3");
    expect(await screen.findByRole("heading", { level: 1, name: "kdv-build02-c" })).toBeInTheDocument();
    const reason = await screen.findByRole("region", { name: "Why it is not running" });
    expect(within(reason).getByText("Low memory")).toBeInTheDocument();
    expect(
      await within(reason).findByText(
        "Free memory on the machine stayed below 15% for 2 min, so runners were paused one by one to protect it.",
      ),
    ).toBeInTheDocument();
    expect(
      within(reason).getByText(
        "It resumes by itself when CPU stays below 50% and free memory above 30% for 5 min; one runner starts every 1 min.",
      ),
    ).toBeInTheDocument();
    expect(within(reason).getByText("Machine detail: MemAvailable 9%")).toBeInTheDocument();
    const events = await screen.findByRole("region", { name: "Events" });
    const items = await within(events).findAllByRole("listitem");
    expect(items[0]).toHaveTextContent(/Suspended.*Low memory.*available 9% < 15%/);
    expect(items[1]).toHaveTextContent(/Held back.*No fresh machine metrics.*Whole machine/);
    await expectAccessible(container);
  });

  it("offers no action while an operation runs and says which one", async () => {
    serve([ghRunner({ id: "g1", operation: { id: "op1", op: "restart", since: "2026-12-01T08:58:00Z" } })]);
    await renderApp("/github-runners/g1");
    expect(await screen.findByText("Operation running: Restarting")).toBeInTheDocument();
    expect(screen.getByText(/Other actions are offered again when it finishes/)).toBeInTheDocument();
    for (const name of ["Start", "Stop", "More actions for kdv-build01-g1"]) expect(screen.queryByRole("button", { name })).not.toBeInTheDocument();
  });

  it("runs an operation, and shows the conflict when another one is already running", async () => {
    const runners = [idle];
    serve(runners);
    server.use(
      http.post("/api/ghrunners/g1/restart", () => {
        runners[0] = { ...idle, operation: { id: "o", op: "restart", since: "2026-12-01T09:00:00Z" } };
        return json(runners[0], 202);
      }),
    );
    const user = userEvent.setup();
    await renderApp("/github-runners/g1");
    await menuAction(user, "kdv-build01-a", "Restart");
    await agree(user, "Restart kdv-build01-a?", "Restart");
    await expectStatus("Restart: sent to kdv-build01-a.");
    expect(await screen.findByText("Operation running: Restarting")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "More actions for kdv-build01-a" })).not.toBeInTheDocument();
  });

  it("maps 409 operation_in_progress to a message", async () => {
    serve([idle]);
    server.use(http.post("/api/ghrunners/g1/update", () => apiError(409, "operation_in_progress")));
    const user = userEvent.setup();
    await renderApp("/github-runners/g1");
    await menuAction(user, "kdv-build01-a", "Update image");
    await agree(user, "Update the image of kdv-build01-a?", "Update image");
    expect(await screen.findByText("Another operation on this runner is still running. Wait for it to finish.")).toBeInTheDocument();
  });

  it("asks before a force stop and confirms with step-up", async () => {
    serve([busy]);
    let posts = 0;
    server.use(
      http.post("/api/ghrunners/g2/force-stop", () => {
        posts++;
        if (posts === 1) return json({ error: "step_up_required", message: "confirm", scope: "ghrunner_force_stop:g2", methods: ["password"] }, 403);
        return json({ ...busy, operation: { id: "o", op: "force_stop", since: "2026-12-01T09:00:00Z" } }, 202);
      }),
      http.post("/api/auth/step-up", () => json({ status: "granted", scope: "ghrunner_force_stop:g2", method: "password", expiresAt: "2026-12-01T09:05:00Z" })),
    );
    const user = userEvent.setup();
    await renderApp("/github-runners/g2");
    await menuAction(user, "kdv-build01-b", "Force stop");
    const dialog = screen.getByRole("alertdialog", { name: "Force stop kdv-build01-b?" });
    await user.click(within(dialog).getByRole("button", { name: "Force stop" }));
    const step = await screen.findByRole("alertdialog", { name: "Confirm it’s you" });
    expect(step).toHaveAccessibleDescription(/Force-stopping a GitHub runner/);
    await fill(user, within(step).getByLabelText("Your password"), "correct horse battery");
    await user.click(within(step).getByRole("button", { name: "Confirm with password" }));
    await waitFor(() => expect(posts).toBe(2));
    await expectStatus("Force stop: sent to kdv-build01-b.");
  });

  it("removes a runner only after the confirmation that names it and a step-up", async () => {
    serve([idle]);
    let posts = 0;
    server.use(
      http.delete("/api/ghrunners/g1", () => {
        posts++;
        if (posts === 1) return json({ error: "step_up_required", message: "confirm", scope: "ghrunner_remove:g1", methods: ["password"] }, 403);
        return json({ ...idle, desired: "removed" }, 202);
      }),
      http.post("/api/auth/step-up", () => json({ status: "granted", scope: "ghrunner_remove:g1", method: "password", expiresAt: "2026-12-01T09:05:00Z" })),
    );
    const user = userEvent.setup();
    await renderApp("/github-runners/g1");
    await menuAction(user, "kdv-build01-a", "Remove");
    const dialog = screen.getByRole("alertdialog", { name: "Remove kdv-build01-a?" });
    expect(dialog).toHaveTextContent(/This cannot be undone/);
    expect(posts).toBe(0);
    await user.click(within(dialog).getByRole("button", { name: "Remove" }));
    const step = await screen.findByRole("alertdialog", { name: "Confirm it’s you" });
    expect(posts).toBe(1);
    await fill(user, within(step).getByLabelText("Your password"), "correct horse battery");
    await user.click(within(step).getByRole("button", { name: "Confirm with password" }));
    await waitFor(() => expect(posts).toBe(2));
  });

  it("fetches the container log on demand", async () => {
    serve([idle]);
    let logs = { pending: false, data: "", truncated: false, at: null as string | null };
    server.use(
      http.get("/api/ghrunners/g1/logs", () => json(logs)),
      http.post("/api/ghrunners/g1/logs", () => {
        logs = { pending: false, data: "√ Connected to GitHub\nListening for Jobs", truncated: true, at: "2026-12-01T08:59:30Z" };
        return json({ ...logs, pending: true, actionId: "a1" }, 202);
      }),
    );
    const user = userEvent.setup();
    await renderApp("/github-runners/g1");
    const card = await screen.findByRole("region", { name: "Container log" });
    expect(await within(card).findByText("No log fetched yet. The machine must be online to send one.")).toBeInTheDocument();
    await user.click(within(card).getByRole("button", { name: "Fetch latest log" }));
    expect(await within(card).findByText(/Listening for Jobs/, {}, { timeout: 6000 })).toBeInTheDocument();
    expect(within(card).getByText(/Only the last lines are shown\./)).toBeInTheDocument();
  });

  it("says when the server did not answer a log request, and stops waiting", async () => {
    serve([idle]);
    let gets = 0;
    server.use(
      http.get("/api/ghrunners/g1/logs", () => {
        gets++;
        return json({ pending: true, actionId: "a1", data: "", truncated: false, at: new Date(Date.now() - 120_000).toISOString() });
      }),
    );
    await renderApp("/github-runners/g1");
    const card = await screen.findByRole("region", { name: "Container log" });
    expect(await within(card).findByText(/did not send the log within a minute/)).toBeInTheDocument();
    expect(within(card).getByRole("button", { name: "Fetch latest log" })).toBeEnabled();
    expect(gets).toBe(1);
  });

  it("explains a pressure reason without thresholds when the policy cannot be read", async () => {
    serve([ghRunner({ id: "g9", actual: "suspended", reason: "disk_pressure" })]);
    server.use(http.get("/api/runners/:id/resource-policy", () => apiError(500, "internal")));
    await renderApp("/github-runners/g9");
    const reason = await screen.findByRole("region", { name: "Why it is not running" });
    expect(await within(reason).findByText("Free some space on the machine; the runner then resumes by itself.")).toBeInTheDocument();
    expect(reason).not.toHaveTextContent("—");
  });

  it("asks before a stop and says what it does", async () => {
    serve([busy]);
    const user = userEvent.setup();
    await renderApp("/github-runners/g2");
    await user.click(await screen.findByRole("button", { name: "Stop" }));
    expect(screen.getByRole("alertdialog", { name: "Stop kdv-build01-b?" })).toHaveAccessibleDescription(
      "Gives the running job up to 60 min to finish, then ends it and stops the runner.",
    );
  });

  it("shows the memory limit and usage in GiB (KIN-415)", async () => {
    serve();
    await renderApp("/github-runners/g1");
    expect(await screen.findByText("Memory: 0.5 GiB of 4 GiB")).toBeInTheDocument();
    expect(screen.getAllByText("4 GiB").length).toBeGreaterThan(0); // the limit line of the facts list
  });

  it("KIN-635: writes the CPU share of the list as the language does", async () => {
    serve([idle]);
    const { container } = await renderApp("/github-runners", "ru");
    const row = (await screen.findByRole("link", { name: "kdv-build01-a" })).closest("tr")!;
    await userEvent.click(within(row).getByRole("button", { name: /kdv-build01-a/, expanded: false }));
    await waitFor(() => expect(container).toHaveTextContent("3,5% машины"));
  });

  it("speaks GiB units in Russian on the list (KIN-415)", async () => {
    serve();
    await renderApp("/github-runners", "ru");
    expect(await screen.findAllByText("Память: 0,5 ГиБ из 4 ГиБ")).not.toHaveLength(0);
  });

  it("speaks Russian", async () => {
    serve();
    await renderApp("/github-runners/g3", "ru");
    const reason = await screen.findByRole("region", { name: "Почему он не работает" });
    expect(within(reason).getByText("Мало памяти")).toBeInTheDocument();
    expect(await within(reason).findByText(/Он возобновится сам, когда CPU будет ниже 50%/)).toBeInTheDocument();
  });
});

describe("GitHub runners: bulk remove, force stop and per-runner settings (KIN-220)", () => {
  it("removes the selected runners after a confirmation naming them and a step-up", async () => {
    serve();
    const bodies: unknown[] = [];
    server.use(
      http.post("/api/ghrunners/bulk", async ({ request }) => {
        bodies.push(await request.json());
        if (bodies.length === 1) return json({ error: "step_up_required", message: "confirm", scope: "ghrunners_bulk:remove", methods: ["password"] }, 403);
        return json({ results: [{ id: "g1" }, { id: "g2" }] });
      }),
      http.post("/api/auth/step-up", () => json({ status: "granted", scope: "ghrunners_bulk:remove", method: "password", expiresAt: "2026-12-01T09:05:00Z" })),
    );
    const user = userEvent.setup();
    const { container } = await renderApp("/github-runners");
    await user.click(await screen.findByRole("checkbox", { name: "Select kdv-build01-a" }));
    await user.click(screen.getByRole("checkbox", { name: "Select kdv-build01-b" }));
    await user.click(screen.getByRole("button", { name: "Remove selected" }));
    const dialog = screen.getByRole("alertdialog", { name: "Remove 2 runners?" });
    expect(within(dialog).getByText(fullText("kdv-build01-b"))).toBeInTheDocument();
    expect(within(dialog).getByText(/This cannot be undone/)).toBeInTheDocument();
    await expectAccessible(container);
    await user.click(within(dialog).getByRole("button", { name: "Remove selected" }));
    const step = await screen.findByRole("alertdialog", { name: "Confirm it’s you" });
    expect(step).toHaveAccessibleDescription(/Changing several GitHub runners/);
    await fill(user, within(step).getByLabelText("Your password"), "correct horse battery");
    await user.click(within(step).getByRole("button", { name: "Confirm with password" }));
    await waitFor(() => expect(bodies).toEqual([{ ids: ["g1", "g2"], op: "remove" }, { ids: ["g1", "g2"], op: "remove" }]));
    await expectStatus("2 runners: request sent.");
  });

  it("force-stops the selected runners", async () => {
    serve();
    const bodies: unknown[] = [];
    server.use(
      http.post("/api/ghrunners/bulk", async ({ request }) => {
        bodies.push(await request.json());
        return json({ results: [{ id: "g2" }] });
      }),
    );
    const user = userEvent.setup();
    await renderApp("/github-runners");
    await user.click(await screen.findByRole("checkbox", { name: "Select kdv-build01-b" }));
    await user.click(screen.getByRole("button", { name: "Force-stop selected" }));
    const dialog = screen.getByRole("alertdialog", { name: "Force-stop 1 runner?" });
    await user.click(within(dialog).getByRole("button", { name: "Force-stop selected" }));
    await waitFor(() => expect(bodies).toEqual([{ ids: ["g2"], op: "force-stop" }]));
  });

  it("links the deploy wizard from the list and its empty state", async () => {
    serve([]);
    await renderApp("/github-runners");
    expect(await screen.findByRole("link", { name: "Deploy the first runners" })).toHaveAttribute("href", "/github-runners/new");
    expect(screen.getByRole("link", { name: "Deploy runners" })).toHaveAttribute("href", "/github-runners/new");
  });

  it("warns on the runner page when jobs use the server's Docker", async () => {
    serve([ghRunner({ id: "g9", name: "kdv-build01-h", dockerMode: "host-socket", trustedHostSocket: true, resourceGuarantee: false })]);
    const { container } = await renderApp("/github-runners/g9");
    expect(await screen.findByText(/Jobs use the machine's own Docker: they are root on the machine/)).toBeInTheDocument();
    expect(screen.getByText(/Limits are not guaranteed/)).toBeInTheDocument();
    // KIN-643: the details are folded; the risk above them is not.
    expect(screen.getByRole("button", { name: "Details" })).toHaveAttribute("aria-expanded", "false");
    await expectAccessible(container);
  });

  it("changes the runner's limits, sending only what changed, and confirms oversubscription", async () => {
    serve([idle]);
    const bodies: unknown[] = [];
    server.use(
      http.patch("/api/ghrunners/g1", async ({ request }) => {
        const b = (await request.json()) as { confirmOversubscription: boolean };
        bodies.push(b);
        if (!b.confirmOversubscription) return json({ error: "oversubscribed", message: "confirm" }, 409);
        return json({ ...idle, resources: { ...idle.resources, cpuMillis: 3000 } });
      }),
    );
    const user = userEvent.setup();
    await renderApp("/github-runners/g1");
    const settings = await screen.findByRole("region", { name: "Settings of this runner" });
    const cpu = within(settings).getByRole("spinbutton", { name: "CPU limit: exact value" });
    await user.clear(cpu);
    await fill(user, cpu, "3");
    await user.tab();
    await user.click(within(settings).getByRole("button", { name: "Save limits" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Exceed the machine's CI capacity?" });
    await user.click(within(dialog).getByRole("button", { name: "Save anyway" }));
    await waitFor(() =>
      expect(bodies).toEqual([
        { cpuMillis: 3000, confirmOversubscription: false },
        { cpuMillis: 3000, confirmOversubscription: true },
      ]),
    );
    await expectStatus("Settings of kdv-build01-a saved.");
  });

  it("shows the limits as sliders with the server's ranges, what fits on the machine and its CI capacity (KIN-409 AC 1-3)", async () => {
    serve([idle]);
    const GiB = 2 ** 30;
    server.use(
      http.get("/api/runners/n1/budget", () =>
        json({ source: "budget", capacity: { cpuMillis: 8000, memoryBytes: 16 * GiB }, allocated: { cpuMillis: 6000, memoryBytes: 12 * GiB },
          available: { cpuMillis: 2000, memoryBytes: 4 * GiB }, runners: 3 }),
      ),
      http.get("/api/runners/n1/metrics", () =>
        json({ sampledAt: null, receivedAt: null, stale: false, metrics: null, history: [], hardware: { cores: 8, threads: 16, memoryBytes: 32 * GiB, cgroupV2: true } }),
      ),
    );
    const user = userEvent.setup();
    const { container } = await renderApp("/github-runners/g1");
    const settings = await screen.findByRole("region", { name: "Settings of this runner" });
    const cpu = within(settings).getByRole("slider", { name: "CPU limit" });
    // The scale ends at the machine's 16 threads once its size is known.
    await waitFor(() => expect(cpu).toHaveAttribute("max", "16"));
    expect(cpu).toHaveAttribute("step", "0.25");
    expect(cpu).toHaveAttribute("aria-valuetext", "2 CPU");
    expect(within(settings).getByRole("slider", { name: "Priority" })).toHaveAttribute("max", "100");
    expect(within(settings).getByRole("slider", { name: "Drain timeout" })).toHaveAttribute("max", "1440");
    // KIN-624: no 0 to enter; stopping at once is its own action, and the line says so.
    expect(within(settings).getByRole("slider", { name: "Drain timeout" })).toHaveAttribute("min", "1");
    expect(within(settings).getByText("How long a stop waits for a running job. To end it at once, use Force stop.")).toBeInTheDocument();
    expect(within(settings).getByRole("slider", { name: "Swap" })).toHaveAttribute("aria-valuetext", "No swap");
    // The other runners have 4 of 8 CPU: this one fits up to 4 CPU.
    expect(await within(settings).findByText("Fits without exceeding the CI capacity: 4 CPU")).toBeInTheDocument();
    const gauge = within(settings).getByRole("progressbar", { name: "CPU of the machine's CI capacity" });
    expect(gauge).toHaveAttribute("aria-valuetext", "6 CPU of 8 CPU (75%)");
    await user.click(cpu);
    await user.keyboard("{End}");
    expect(gauge).toHaveAttribute("aria-valuetext", "20 CPU of 8 CPU (250%)");
    expect(within(settings).getByText("Over the limit")).toBeInTheDocument();
    await user.click(within(settings).getByRole("button", { name: "Reset to 2 CPU: CPU limit" }));
    expect(gauge).toHaveAttribute("aria-valuetext", "6 CPU of 8 CPU (75%)");
    await expectAccessible(container);
  });

  it("ends the memory scale at the live memory when the hardware says 0 (KIN-409 review)", async () => {
    serve([idle]);
    server.use(
      http.get("/api/runners/n1/metrics", () =>
        json({
          sampledAt: null, receivedAt: null, stale: false, history: [], hardware: { cores: 0, threads: 0, memoryBytes: 0, cgroupV2: true },
          metrics: { intervalSec: 15, ageSeconds: 1, cpu: { usagePercent: 10, cores: 8 }, memory: { totalBytes: 32 * 2 ** 30, availableBytes: 2 ** 34, swapTotalBytes: 0, swapUsedBytes: 0 } },
        }),
      ),
    );
    await renderApp("/github-runners/g1");
    const settings = await screen.findByRole("region", { name: "Settings of this runner" });
    await waitFor(() => expect(within(settings).getByRole("slider", { name: "Memory limit" })).toHaveAttribute("max", "32"));
    expect(within(settings).getByRole("slider", { name: "CPU limit" })).toHaveAttribute("max", "8");
  });

  it("shows and keeps a stored CPU limit below a quarter of a CPU (KIN-409 review)", async () => {
    const small = ghRunner({ id: "g1", name: "kdv-build01-a", nodeId: "n1", resources: { cpuMillis: 100, memoryBytes: 2 ** 30, swapBytes: 0, cpuWeight: 100 } });
    serve([small]);
    const bodies: unknown[] = [];
    server.use(http.patch("/api/ghrunners/g1", async ({ request }) => (bodies.push(await request.json()), json(small))));
    const user = userEvent.setup();
    await renderApp("/github-runners/g1");
    const settings = await screen.findByRole("region", { name: "Settings of this runner" });
    expect(within(settings).getByRole("slider", { name: "CPU limit" })).toHaveAttribute("aria-valuetext", "0.1 CPU");
    const priority = within(settings).getByRole("spinbutton", { name: "Priority: exact value" });
    await user.clear(priority);
    await fill(user, priority, "60");
    await user.tab();
    await user.click(within(settings).getByRole("button", { name: "Save priority" }));
    await waitFor(() => expect(bodies).toEqual([{ priority: 60, confirmOversubscription: false }]));
  });

  it("keeps a change made while the save is on its way (KIN-409 review)", async () => {
    serve([idle]);
    let answer = () => {};
    let stored = idle;
    const bodies: unknown[] = [];
    server.use(
      http.get("/api/ghrunners/g1", () => json(stored)),
      http.patch("/api/ghrunners/g1", async ({ request }) => {
        const b = (await request.json()) as { priority?: number; drainTimeoutSec?: number };
        bodies.push(b);
        if (bodies.length === 1) await new Promise<void>((r) => (answer = r));
        stored = { ...stored, ...(b.priority !== undefined && { priority: b.priority }), ...(b.drainTimeoutSec !== undefined && { drainTimeoutSec: b.drainTimeoutSec }) };
        return json(stored);
      }),
    );
    const user = userEvent.setup();
    await renderApp("/github-runners/g1");
    const settings = await screen.findByRole("region", { name: "Settings of this runner" });
    const exact = (name: string) => within(settings).getByRole("spinbutton", { name: `${name}: exact value` });
    await user.clear(exact("Priority"));
    await fill(user, exact("Priority"), "70");
    await user.tab();
    await user.click(within(settings).getByRole("button", { name: "Save priority" }));
    // The other line saves on its own while the first is on its way, and nothing is dropped.
    await user.clear(exact("Priority"));
    await fill(user, exact("Priority"), "75");
    await user.tab();
    await user.clear(exact("Drain timeout"));
    await fill(user, exact("Drain timeout"), "30");
    await user.click(within(settings).getByRole("button", { name: "Save wait" }));
    await waitFor(() => expect(bodies).toContainEqual({ drainTimeoutSec: 1800, confirmOversubscription: false }));
    answer();
    await waitFor(() => expect(bodies).toEqual([{ priority: 70, confirmOversubscription: false }, { drainTimeoutSec: 1800, confirmOversubscription: false }]));
    // The priority moved meanwhile is still unsaved.
    expect(exact("Priority").closest("details")!.querySelector("summary")).toHaveTextContent("Unsaved changes");
    expect(exact("Priority")).toHaveValue(75);
    expect(exact("Drain timeout").closest("details")!.querySelector("summary")).not.toHaveTextContent("Unsaved changes");
  });

  it("shows a server refusal of the limits on the form (KIN-409 AC 2)", async () => {
    serve([idle]);
    server.use(http.patch("/api/ghrunners/g1", () => apiError(422, "validation")));
    const user = userEvent.setup();
    await renderApp("/github-runners/g1");
    const settings = await screen.findByRole("region", { name: "Settings of this runner" });
    const priority = within(settings).getByRole("spinbutton", { name: "Priority: exact value" });
    await user.clear(priority);
    await fill(user, priority, "70");
    await user.tab();
    await user.click(within(settings).getByRole("button", { name: "Save priority" }));
    expect(await within(settings).findByRole("alert")).toBeInTheDocument();
  });

  it("gives the runner its own schedule or returns it to the server's", async () => {
    const own = ghRunner({ id: "g1", name: "kdv-build01-a", schedule: { timezone: "UTC", windows: [{ days: ["sat", "sun"], start: "00:00", stop: "23:59" }] } });
    serve([own]);
    const bodies: unknown[] = [];
    server.use(
      http.put("/api/ghrunners/g1/schedule", async ({ request }) => {
        bodies.push(await request.json());
        return json({ ...own, schedule: null });
      }),
    );
    const user = userEvent.setup();
    const { container } = await renderApp("/github-runners/g1");
    const form = await screen.findByRole("form", { name: "Schedule" });
    expect(within(form).getByRole("radio", { name: "On its own schedule" })).toBeChecked();
    expect(within(form).getByLabelText("Time zone")).toHaveValue("UTC");
    await expectAccessible(container);
    await user.click(within(form).getByRole("radio", { name: "As the machine's schedule" }));
    await user.click(within(form).getByRole("button", { name: "Save schedule" }));
    await waitFor(() => expect(bodies).toEqual([{ schedule: null }]));
  });

  it("keeps unsaved schedule edits when the limits are saved", async () => {
    serve([idle]);
    server.use(http.patch("/api/ghrunners/g1", () => json({ ...idle, priority: 70, updatedAt: "2026-12-01T09:01:00Z" })));
    const user = userEvent.setup();
    await renderApp("/github-runners/g1");
    const schedule = await screen.findByRole("form", { name: "Schedule" });
    await user.click(within(schedule).getByRole("radio", { name: "On its own schedule" }));
    const settings = screen.getByRole("region", { name: "Settings of this runner" });
    const priority = within(settings).getByRole("spinbutton", { name: "Priority: exact value" });
    await user.clear(priority);
    await fill(user, priority, "70");
    await user.tab();
    await user.click(within(settings).getByRole("button", { name: "Save priority" }));
    await expectStatus("Settings of kdv-build01-a saved.");
    expect(within(screen.getByRole("form", { name: "Schedule" })).getByRole("radio", { name: "On its own schedule" })).toBeChecked();
  });
});

describe("GitHub runners: dind on a public repository (KIN-223)", () => {
  const stopped = ghRunner({ id: "g9", name: "kdv-build01-oss", repository: "acme/oss", manualOff: true, actual: "disabled" });

  it("asks to accept the risk, then confirms the start with step-up", async () => {
    serve([stopped]);
    const bodies: unknown[] = [];
    server.use(
      http.post("/api/ghrunners/g9/start", async ({ request }) => {
        const text = await request.text();
        bodies.push(text ? JSON.parse(text) : null);
        if (bodies.length === 1) return apiError(409, "public_repository_dind");
        if (bodies.length === 2) return json({ error: "step_up_required", message: "confirm", scope: "ghrunner_public_dind:g9", methods: ["password"] }, 403);
        return json({ ...stopped, manualOff: false, operation: { id: "o", op: "start", since: "2026-12-01T09:00:00Z" } }, 202);
      }),
      http.post("/api/auth/step-up", () => json({ status: "granted", scope: "ghrunner_public_dind:g9", method: "password", expiresAt: "2026-12-01T09:05:00Z" })),
    );
    const user = userEvent.setup();
    const { container } = await renderApp("/github-runners/g9");
    await user.click(await screen.findByRole("button", { name: "Start" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Start kdv-build01-oss on a public repository?" });
    expect(dialog).toHaveTextContent(/pull request from a fork/);
    await expectAccessible(container);
    await user.click(within(dialog).getByRole("button", { name: "Start anyway" }));
    const step = await screen.findByRole("alertdialog", { name: "Confirm it’s you" });
    await fill(user, within(step).getByLabelText("Your password"), "correct horse battery");
    await user.click(within(step).getByRole("button", { name: "Confirm with password" }));
    await waitFor(() => expect(bodies).toHaveLength(3));
    expect(bodies).toEqual([null, { confirmPublicDind: true }, { confirmPublicDind: true }]);
    await expectStatus("Start: sent to kdv-build01-oss.");
  });

  it("does not start when the risk is not accepted", async () => {
    serve([stopped]);
    let posts = 0;
    server.use(
      http.post("/api/ghrunners/g9/start", () => {
        posts++;
        return apiError(409, "public_repository_dind");
      }),
    );
    const user = userEvent.setup();
    await renderApp("/github-runners/g9");
    await user.click(await screen.findByRole("button", { name: "Start" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Start kdv-build01-oss on a public repository?" });
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(posts).toBe(1);
  });

  it("explains a bulk start refused for a public repository", async () => {
    serve([stopped]);
    server.use(http.post("/api/ghrunners/bulk", () => json({ results: [{ id: "g9", error: "public_repository_dind" }] })));
    const user = userEvent.setup();
    await renderApp("/github-runners");
    await user.click(await screen.findByRole("checkbox", { name: "Select kdv-build01-oss" }));
    await user.click(screen.getByRole("button", { name: "Start selected" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Start selected" }));
    expect(await screen.findByText(/kdv-build01-oss: public repository — start it from its page to confirm the risk/)).toBeInTheDocument();
  });
});

describe("GitHub App suspended by the repository's account (KIN-619)", () => {
  const cut = ghRunner({
    id: "g4", name: "kdv-build01-d", nodeId: "n1", repository: "acme/web", actual: "failed", reason: "repo_unavailable",
    installationSuspended: true,
  });

  it("says so in the list, with what lifts it, and not that the repository is gone", async () => {
    serve([idle, cut]);
    await renderApp("/github-runners");
    const row = (await screen.findByRole("link", { name: "kdv-build01-d" })).closest("tr")!;
    expect(within(row).getByText("App suspended")).toBeInTheDocument();
    expect(within(row).queryByText("Repository unavailable")).not.toBeInTheDocument();
    const other = screen.getByRole("link", { name: "kdv-build01-a" }).closest("tr")!;
    expect(within(other).queryByText("App suspended")).not.toBeInTheDocument();
  });

  it("explains it on the runner's page instead of the reasons it causes", async () => {
    serve([cut]);
    const { container } = await renderApp("/github-runners/g4");
    const card = await screen.findByRole("region", { name: "GitHub App suspended" });
    expect(card).toHaveTextContent("acme has suspended the GitHub App");
    expect(card).toHaveTextContent("Settings → GitHub Apps");
    expect(screen.queryByRole("region", { name: "Why it is not running" })).not.toBeInTheDocument();
    await expectAccessible(container);
  });

  it("says in the remove dialogs that the runner's entry stays on GitHub", async () => {
    serve([idle, cut]);
    const user = userEvent.setup();
    await renderApp("/github-runners/g4");
    await menuAction(user, "kdv-build01-d", "Remove");
    const one = screen.getByRole("alertdialog", { name: "Remove kdv-build01-d?" });
    expect(one).toHaveTextContent("stays on GitHub until someone removes it there");
    expect(one).not.toHaveTextContent("GitHub registration are deleted");
  });

  it("says so for a bulk removal that includes such a runner, and only then", async () => {
    serve([idle, cut]);
    const user = userEvent.setup();
    await renderApp("/github-runners");
    await user.click(await screen.findByRole("checkbox", { name: "Select kdv-build01-a" }));
    await user.click(screen.getByRole("button", { name: "Remove selected" }));
    expect(screen.getByRole("alertdialog")).not.toHaveTextContent("stay on GitHub");
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Cancel" }));
    await user.click(screen.getByRole("checkbox", { name: "Select kdv-build01-d" }));
    await user.click(screen.getByRole("button", { name: "Remove selected" }));
    expect(screen.getByRole("alertdialog")).toHaveTextContent("stay on GitHub until someone removes them there");
  });
});

describe("GitHub refuses the App access to the repository's account (KIN-621)", () => {
  const cut = (installationRefusal: "ip_allow_list" | "permission_missing" | "forbidden") =>
    ghRunner({ id: "g4", name: "kdv-build01-d", nodeId: "n1", repository: "acme/web", actual: "failed", reason: "repo_unavailable", installationRefusal });

  it("marks the runner in the list, not as a gone repository", async () => {
    serve([idle, cut("ip_allow_list")]);
    await renderApp("/github-runners");
    const row = (await screen.findByRole("link", { name: "kdv-build01-d" })).closest("tr")!;
    expect(within(row).getByText("No GitHub access")).toBeInTheDocument();
    expect(within(row).queryByText("Repository unavailable")).not.toBeInTheDocument();
  });

  it.each([
    ["ip_allow_list", /IP allow list of acme/, /adds this server's public IP address/],
    ["permission_missing", /acme has not accepted the permissions/, /accepts the app's permission request/],
    ["forbidden", /no more precise reason/, /whether the account or the app is restricted/],
  ] as const)("says why and what to do for %s", async (refusal, why, what) => {
    serve([cut(refusal)]);
    const { container } = await renderApp("/github-runners/g4");
    const card = await screen.findByRole("region", { name: "GitHub refuses the App" });
    expect(card).toHaveTextContent(why);
    expect(card).toHaveTextContent(what);
    expect(screen.queryByRole("region", { name: "Why it is not running" })).not.toBeInTheDocument();
    await expectAccessible(container);
  });

  it("offers no re-registration and says that a removal leaves the entry on GitHub", async () => {
    serve([ghRunner({ id: "g1", name: "kdv-build01-a", actual: "offline", registration: "lost", installationRefusal: "forbidden" })]);
    const user = userEvent.setup();
    await renderApp("/github-runners/g1");
    await screen.findByRole("heading", { level: 1, name: "kdv-build01-a" });
    expect(screen.queryByRole("button", { name: "Re-register" })).not.toBeInTheDocument();
    await menuAction(user, "kdv-build01-a", "Remove");
    expect(screen.getByRole("alertdialog")).toHaveTextContent("stays on GitHub until someone removes it there");
  });

  it("says so for a bulk removal that includes such a runner", async () => {
    serve([idle, cut("forbidden")]);
    const user = userEvent.setup();
    await renderApp("/github-runners");
    await user.click(await screen.findByRole("checkbox", { name: "Select kdv-build01-d" }));
    await user.click(screen.getByRole("button", { name: "Remove selected" }));
    expect(screen.getByRole("alertdialog")).toHaveTextContent("GitHub refuses the App for some of them");
  });
});

describe("GitHub runner page: one notice, actions that make sense, settings in lines (KIN-623)", () => {
  const head = () => within(document.querySelector<HTMLElement>(".page-head-actions")!);
  const menuItems = async (user: ReturnType<typeof userEvent.setup>, name: string) => {
    await user.click(screen.getByRole("button", { name: `More actions for ${name}` }));
    return screen.getAllByRole("menuitem").map((i) => i.textContent);
  };

  it("shows one notice for two reasons: the one to act on first, the other below it in short", async () => {
    serve([ghRunner({ ...suspended, repository: "acme/web", installationSuspended: true })]);
    await renderApp("/github-runners/g3");
    const notice = await screen.findByRole("region", { name: "GitHub App suspended" });
    expect(screen.queryByRole("region", { name: "Why it is not running" })).not.toBeInTheDocument();
    expect(notice).toHaveTextContent(/acme has suspended.*Low memory/);
    expect(await within(notice).findByText(/It resumes by itself when CPU stays below 50%/)).toBeInTheDocument();
    expect(notice).toHaveTextContent(/stayed below 15% for 2 min/);
    expect(notice).toHaveTextContent("Machine detail: MemAvailable 9%");
  });

  it("offers Stop for a running runner and keeps the rare and destructive actions in the menu", async () => {
    serve([idle]);
    const user = userEvent.setup();
    await renderApp("/github-runners/g1");
    await screen.findByRole("heading", { level: 1, name: "kdv-build01-a" });
    expect(head().getByRole("button", { name: "Stop" })).toBeEnabled();
    expect(screen.queryByRole("button", { name: "Start" })).not.toBeInTheDocument();
    expect(await menuItems(user, "kdv-build01-a")).toEqual(["Drain", "Restart", "Update image", "Re-register", "Force stop", "Remove"]);
  });

  it("explains an action where it is confirmed, not in a list on the page", async () => {
    serve([idle]);
    let posts = 0;
    server.use(http.post("/api/ghrunners/g1/drain", () => (posts++, json(idle, 202))));
    const user = userEvent.setup();
    await renderApp("/github-runners/g1");
    await screen.findByRole("heading", { level: 1, name: "kdv-build01-a" });
    expect(screen.queryByText(/Takes no new jobs/)).not.toBeInTheDocument();
    await menuItems(user, "kdv-build01-a");
    await user.click(screen.getByRole("menuitem", { name: "Drain" }));
    const dialog = screen.getByRole("alertdialog", { name: "Drain kdv-build01-a?" });
    expect(dialog).toHaveAccessibleDescription(/Takes no new jobs/);
    expect(posts).toBe(0);
    await user.click(within(dialog).getByRole("button", { name: "Drain" }));
    await waitFor(() => expect(posts).toBe(1));
  });

  it("puts what brings the runner back first, and does not offer what a suspended App refuses", async () => {
    serve([ghRunner({ id: "g1", name: "kdv-build01-a", actual: "offline", registration: "lost", reason: "registration_lost" })]);
    await renderApp("/github-runners/g1");
    await screen.findByRole("heading", { level: 1, name: "kdv-build01-a" });
    expect(head().getByRole("button", { name: "Re-register" })).toBeEnabled();
  });

  it("does not offer to re-register while the App is suspended", async () => {
    serve([ghRunner({ id: "g1", name: "kdv-build01-a", actual: "offline", registration: "lost", installationSuspended: true })]);
    const user = userEvent.setup();
    await renderApp("/github-runners/g1");
    await screen.findByRole("heading", { level: 1, name: "kdv-build01-a" });
    expect(screen.queryByRole("button", { name: "Re-register" })).not.toBeInTheDocument();
    expect(await menuItems(user, "kdv-build01-a")).not.toContain("Re-register");
  });

  it("shows each setting on one line with the value in use and where it comes from", async () => {
    serve([ghRunner({ id: "g1", nodeId: "n1", name: "kdv-build01-a", priority: 30 })]);
    server.use(
      http.get("/api/runners/:id/schedule", () =>
        json({ schedule: { timezone: "UTC", windows: [{ days: ["mon", "tue", "wed", "thu", "fri"], start: "08:00", stop: "20:00" }] }, onBoot: "respect_policy" }),
      ),
    );
    const user = userEvent.setup();
    const { container } = await renderApp("/github-runners/g1");
    const settings = await screen.findByRole("region", { name: "Settings of this runner" });
    const line = (title: string) => within(settings).getByRole("heading", { level: 3, name: title }).closest("details")!;
    expect(line("Limits")).toHaveTextContent("2 CPU · 4 GiB · No swapStandard");
    expect(line("Priority")).toHaveTextContent("30Set for this runner");
    expect(line("Wait on stop")).toHaveTextContent("60 minStandard");
    await waitFor(() => expect(line("Schedule")).toHaveTextContent("Mon–Fri 08:00–20:00 (UTC)Machine's schedule"));
    for (const name of ["Limits", "Priority", "Wait on stop", "Schedule"]) expect(line(name)).not.toHaveAttribute("open");

    // Typed values stay when the line is closed, and the closed line says they are not saved.
    await user.click(within(settings).getByRole("heading", { name: "Priority" }));
    const exact = within(line("Priority")).getByRole("spinbutton", { name: "Priority: exact value" });
    await user.clear(exact);
    await fill(user, exact, "80");
    await user.tab();
    await user.click(within(settings).getByRole("heading", { name: "Priority" }));
    expect(line("Priority")).not.toHaveAttribute("open");
    expect(line("Priority").querySelector("summary")).toHaveTextContent("Unsaved changes");
    expect(exact).toHaveValue(80);
    await expectAccessible(container);
  });
});

describe("GitHub runner page: what the review found (KIN-623)", () => {
  const ready = (name = "kdv-build01-a") => screen.findByRole("heading", { level: 1, name });
  const settings = () => screen.getByRole("region", { name: "Settings of this runner" });
  const line = (title: string) => within(settings()).getByRole("heading", { level: 3, name: title }).closest("details")!;
  const stopped = ghRunner({ id: "g1", nodeId: "n1", name: "kdv-build01-a", manualOff: true, actual: "failed" });

  it("starts, and never restarts, a runner the Owner stopped; an update says when the container is new", async () => {
    serve([stopped]);
    const user = userEvent.setup();
    await renderApp("/github-runners/g1");
    await ready();
    expect(screen.getByRole("button", { name: "Start" })).toBeEnabled();
    await user.click(screen.getByRole("button", { name: "More actions for kdv-build01-a" }));
    expect(screen.queryByRole("menuitem", { name: "Restart" })).not.toBeInTheDocument();
    await user.click(screen.getByRole("menuitem", { name: "Update image" }));
    expect(screen.getByRole("alertdialog")).toHaveAccessibleDescription("Pulls the image again; the container is recreated at the next start.");
  });

  it("names the runner's own wait in the stop and restart questions", async () => {
    serve([ghRunner({ id: "g1", nodeId: "n1", name: "kdv-build01-a", drainTimeoutSec: 900 })]);
    const user = userEvent.setup();
    await renderApp("/github-runners/g1");
    await ready();
    await user.click(screen.getByRole("button", { name: "Stop" }));
    expect(screen.getByRole("alertdialog")).toHaveAccessibleDescription(/up to 15 min/);
    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("button", { name: "More actions for kdv-build01-a" }));
    await user.click(screen.getByRole("menuitem", { name: "Restart" }));
    expect(screen.getByRole("alertdialog")).toHaveAccessibleDescription(
      "Gives the running job up to 15 min to finish, then ends it and starts the runner again.",
    );
  });

  it.each(["directly", "after accepting a public repository's risk"])("puts the focus on the page's heading after a start, %s", async (how) => {
    const runners = [ghRunner({ id: "g1", nodeId: "n1", name: "kdv-build01-a", manualOff: true, actual: "disabled" })];
    serve(runners);
    let posts = 0;
    server.use(
      http.post("/api/ghrunners/g1/start", () => {
        if (how !== "directly" && ++posts === 1) return apiError(409, "public_repository_dind");
        runners[0] = { ...runners[0]!, manualOff: false, operation: { id: "o", op: "start", since: "2026-12-01T09:00:00Z" } };
        return json(runners[0], 202);
      }),
    );
    const user = userEvent.setup();
    await renderApp("/github-runners/g1");
    const heading = await ready();
    await user.click(screen.getByRole("button", { name: "Start" }));
    if (how !== "directly") await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Start anyway" }));
    await waitFor(() => expect(heading).toHaveFocus());
  });

  it("says what is wanted only when the state shows otherwise, in one phrase", async () => {
    serve([idle]);
    await renderApp("/github-runners/g1");
    await ready();
    expect(screen.queryByText(/Should be running|Wanted:/)).not.toBeInTheDocument();
    serve([ghRunner({ id: "g9", nodeId: "n1", name: "kdv-build01-h", actual: "failed" })]);
    await renderApp("/github-runners/g9");
    expect(await screen.findByText(/Should be running/)).toBeInTheDocument();
  });

  it("keeps the machine's link easy to touch", async () => {
    serve([idle]);
    await renderApp("/github-runners/g1");
    await ready();
    expect(screen.getByRole("link", { name: "build-01" })).toHaveClass("tap-link");
  });

  it("shows a limit between the slider's steps the same in both places, and saving nothing sends nothing", async () => {
    const r = ghRunner({ id: "g1", nodeId: "n1", name: "kdv-build01-a", resources: { cpuMillis: 2000, memoryBytes: 8_000_000_000, swapBytes: 1_000_000_000, cpuWeight: 100 } });
    serve([r]);
    const bodies: unknown[] = [];
    server.use(http.patch("/api/ghrunners/g1", async ({ request }) => (bodies.push(await request.json()), json(r))));
    const user = userEvent.setup();
    await renderApp("/github-runners/g1");
    await ready();
    expect(line("Limits").querySelector("summary")).toHaveTextContent("7.45 GiB · swap 0.93 GiB");
    await user.click(within(settings()).getByRole("heading", { name: "Limits" }));
    const exact = within(line("Limits")).getByRole("spinbutton", { name: "Memory limit: exact value" });
    expect(exact).toHaveValue(7.45);
    expect(within(line("Limits")).getByRole("spinbutton", { name: "Swap: exact value" })).toHaveValue(0.93);
    await user.click(exact);
    await user.tab();
    await user.clear(exact);
    await fill(user, exact, "7.45");
    await user.tab();
    await user.click(within(line("Limits")).getByRole("button", { name: "Save limits" }));
    expect(line("Limits").querySelector("summary")).not.toHaveTextContent("Unsaved changes");
    expect(bodies).toEqual([]);
  });

  it("saves only the fields of the line saved, though another line has changes", async () => {
    serve([idle]);
    const bodies: unknown[] = [];
    server.use(http.patch("/api/ghrunners/g1", async ({ request }) => (bodies.push(await request.json()), json({ ...idle, priority: 70 }))));
    const user = userEvent.setup();
    await renderApp("/github-runners/g1");
    await ready();
    for (const [name, value] of [["Priority", "70"], ["Drain timeout", "30"]] as const) {
      const field = within(settings()).getByRole("spinbutton", { name: `${name}: exact value` });
      await user.clear(field);
      await fill(user, field, value);
      await user.tab();
    }
    await user.click(within(settings()).getByRole("button", { name: "Save priority" }));
    await expectStatus("Settings of kdv-build01-a saved.");
    expect(bodies).toEqual([{ priority: 70, confirmOversubscription: false }]);
  });

  it("closes a line without saving: Cancel brings the stored values back and focuses the line", async () => {
    serve([idle]);
    const user = userEvent.setup();
    await renderApp("/github-runners/g1");
    await ready();
    await user.click(within(settings()).getByRole("heading", { name: "Priority" }));
    const field = within(line("Priority")).getByRole("spinbutton", { name: "Priority: exact value" });
    await user.clear(field);
    await fill(user, field, "70");
    await user.tab();
    await user.click(within(line("Priority")).getByRole("button", { name: "Cancel" }));
    expect(line("Priority")).not.toHaveAttribute("open");
    expect(field).toHaveValue(50);
    expect(line("Priority").querySelector("summary")).not.toHaveTextContent("Unsaved changes");
    expect(line("Priority").querySelector("summary")).toHaveFocus();

    await user.click(within(settings()).getByRole("heading", { name: "Schedule" }));
    const schedule = () => within(line("Schedule"));
    await user.click(schedule().getByRole("radio", { name: "On its own schedule" }));
    await user.click(schedule().getByRole("button", { name: "Cancel" }));
    expect(line("Schedule")).not.toHaveAttribute("open");
    expect(schedule().getByRole("radio", { name: "As the machine's schedule" })).toBeChecked();
    expect(line("Schedule").querySelector("summary")).toHaveFocus();
  });
});
