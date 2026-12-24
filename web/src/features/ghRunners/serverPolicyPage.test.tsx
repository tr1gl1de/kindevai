import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";
import type { NodeBudget, NodeMetrics, NodeMetricsSample, NodePolicy, NodeSchedule, ResourcePolicy, Runner } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";
import { defaultPolicy } from "./policy";

const node: Runner = {
  id: "n1", status: "approved", fingerprint: "SHA256:x", publicKey: "k", hostname: "build-01", os: "linux", arch: "amd64", version: "0.1.0",
  enrolledAt: "2026-11-24T10:00:00Z", approvedAt: "2026-11-24T10:00:00Z", disabledAt: null, revokedAt: null,
  lastSeenAt: "2026-12-01T08:59:00Z", projects: [], availability: "online", lastHeartbeatAt: "2026-12-01T08:59:00Z", capabilities: null,
};
const GiB = 2 ** 30;
const budget: NodeBudget = {
  source: "budget", capacity: { cpuMillis: 8000, memoryBytes: 12 * GiB }, allocated: { cpuMillis: 4000, memoryBytes: 8 * GiB },
  available: { cpuMillis: 4000, memoryBytes: 4 * GiB }, runners: 2,
};
const metrics: NodeMetrics = {
  sampledAt: null, receivedAt: null, stale: false, metrics: null, history: [],
  hardware: { cores: 8, threads: 16, memoryBytes: 16 * GiB, cgroupV2: true },
};
function serve(schedule: NodeSchedule = { schedule: null, onBoot: "respect_policy" }, stored: ResourcePolicy = defaultPolicy()) {
  /** What the server holds: a test changes it to stand for a change made elsewhere. */
  const current: NodePolicy = { policy: stored, default: true, budget: { cpuMillis: 8000, memoryBytes: 12 * GiB }, updatedAt: null };
  const puts: Pick<NodePolicy, "policy" | "budget">[] = [];
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/runners", () => json([node])),
    http.get("/api/runners/n1", () => json(node)),
    http.get("/api/runners/n1/resource-policy", () => json(current)),
    http.put("/api/runners/n1/resource-policy", async ({ request }) => {
      const b = (await request.json()) as NodePolicy;
      puts.push(b);
      Object.assign(current, b);
      return json({ ...current, default: false, updatedAt: "2026-12-01T09:00:00Z" });
    }),
    http.get("/api/runners/n1/budget", () => json(budget)),
    http.get("/api/runners/n1/metrics", () => json(metrics)),
    http.get("/api/runners/n1/schedule", () => json(schedule)),
  );
  return { current, puts };
}

/** Thresholds someone set before (through this page's earlier version or the API). */
function ownThresholds(change: (p: ResourcePolicy) => void = () => {}): ResourcePolicy {
  const p = defaultPolicy();
  p.suspend.cpuAbovePercent = 70;
  p.disk.minFreeBytes = 20 * GiB;
  change(p);
  return p;
}

const policyForm = () => screen.findByRole("form", { name: "Resource policy" });
/** The number twin of a slider (ui/Slider), where an exact value is typed. */
const exact = (within_: HTMLElement, name: string) => within(within_).getByRole("spinbutton", { name: `${name}: exact value` });
/** Types a value into a slider's number twin and leaves it, as a person does. */
async function set(user: ReturnType<typeof userEvent.setup>, field: HTMLElement, value: string) {
  await user.clear(field);
  await fill(user, field, value);
  await user.tab();
}
const save = (user: ReturnType<typeof userEvent.setup>, form: HTMLElement) => user.click(within(form).getByRole("button", { name: "Save changes" }));
const pauseBox = (form: HTMLElement) => within(form).getByRole("checkbox", { name: /^Pause under load/ });
const advanced = (form: HTMLElement) => within(form).getByRole("heading", { level: 2, name: "Advanced" }).closest("details")!;
const open = (user: ReturnType<typeof userEvent.setup>, form: HTMLElement) => user.click(within(form).getByRole("heading", { level: 2, name: "Advanced" }));

describe("server resource policy (KIN-587)", () => {
  it("asks only for the CPU and memory limits and a pause under load; the schedule is apart", async () => {
    serve();
    const { container } = await renderApp("/machines/n1/policy");
    expect(await screen.findByRole("heading", { level: 1, name: "Resource policy of build-01" })).toBeInTheDocument();
    const form = await policyForm();
    expect(within(form).getAllByRole("heading", { level: 2 }).map((h) => h.textContent)).toEqual(["CI budget", "Under load", "Schedule", "Advanced"]);
    expect(within(form).getAllByRole("slider").map((s) => s.getAttribute("aria-valuetext"))).toEqual(["8 CPU", "12 GiB"]);
    expect(within(form).getAllByRole("checkbox")).toHaveLength(1);
    expect(pauseBox(form)).toBeChecked();
    expect(pauseBox(form)).toHaveAccessibleDescription(/A running job gets the runner’s “Wait on stop” to finish/);
    expect(advanced(form)).not.toHaveAttribute("open");
    expect(within(advanced(form)).getByText("Standard thresholds")).toBeInTheDocument();
    expect(within(form).getByText("8 CPU · 4 GiB")).toBeInTheDocument();
    expect(within(form).getByRole("progressbar", { name: "CPU given to runners" })).toHaveAttribute("aria-valuetext", "4 CPU of 8 CPU (50%)");
    await expectAccessible(container);
  });

  it("saving only a limit sends the hidden thresholds as they are stored", async () => {
    const stored = ownThresholds((p) => ((p.suspend.psiMemorySomeAvg60 = 0.5), (p.autoResume = false)));
    const { puts } = serve(undefined, stored);
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    await set(user, exact(form, "CPU"), "6.5");
    await save(user, form);
    await expectStatus("Saved. The machine applies it within seconds.");
    expect(puts).toEqual([{ policy: stored, budget: { cpuMillis: 6500, memoryBytes: 12 * GiB } }]);
  });

  it("does not put old values back over a newer state of the server", async () => {
    const { current, puts } = serve();
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    await set(user, exact(form, "CPU"), "6");
    // Changed elsewhere after this page read it: nothing here has asked the server again.
    current.policy = ownThresholds();
    current.budget = { cpuMillis: 8000, memoryBytes: 10 * GiB };
    await save(user, form);
    await expectStatus("Saved. The machine applies it within seconds.");
    expect(puts).toEqual([{ policy: ownThresholds(), budget: { cpuMillis: 6000, memoryBytes: 10 * GiB } }]);
  });

  it("saves nothing when the server's state cannot be read first", async () => {
    const { puts } = serve();
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    await set(user, exact(form, "CPU"), "6");
    server.use(http.get("/api/runners/n1/resource-policy", () => apiError(500, "internal")));
    await save(user, form);
    expect(await within(form).findByText(/^The budget and the rules are not saved\./)).toBeInTheDocument();
    expect(puts).toEqual([]);
  });

  it("says that own thresholds are saved and changes none of them by itself", async () => {
    const stored = ownThresholds();
    const { puts } = serve(undefined, stored);
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    // The summary of the closed part names what differs.
    expect(within(advanced(form)).getByText("Own thresholds saved: CPU above 70 %, free disk 20 GiB")).toBeInTheDocument();
    await open(user, form);
    expect(within(advanced(form)).getAllByRole("listitem").map((x) => x.textContent.replaceAll("\u00a0", " "))).toEqual([
      "Pause when CPU use is above: 70 % (standard: 85 %)",
      "Keep free disk space: 20 GiB (standard: 10 GiB)",
    ]);
    expect(within(form).queryByText("Unsaved changes")).not.toBeInTheDocument();
    expect(puts).toEqual([]);
  });

  it("returns the standard thresholds only after a confirmation", async () => {
    const stored = ownThresholds((p) => ((p.autoResume = false), (p.critical.forceStop = true)));
    const { puts } = serve(undefined, stored);
    const user = userEvent.setup();
    const { container } = await renderApp("/machines/n1/policy");
    const form = await policyForm();
    await open(user, form);
    await user.click(within(form).getByRole("button", { name: "Restore standard values" }));
    const dialog = screen.getByRole("alertdialog", { name: "Restore the standard values?" });
    expect(within(dialog).getByText(/CPU use is above: 70 % → 85 %/)).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(within(form).queryByText("Unsaved changes")).not.toBeInTheDocument();
    await user.click(within(form).getByRole("button", { name: "Restore standard values" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Restore" }));
    expect(within(advanced(form)).getByText("Standard thresholds, not saved yet")).toBeInTheDocument();
    await expectAccessible(container);
    await save(user, form);
    await expectStatus("Saved. The machine applies it within seconds.");
    // What was listed goes back; the force stop, a choice of its own, stays.
    const want = defaultPolicy();
    want.critical.forceStop = true;
    expect(puts).toEqual([{ policy: want, budget: { cpuMillis: 8000, memoryBytes: 12 * GiB } }]);
  });

  it("turning the pause on turns the governor, the suspension and the return on, never the force stop", async () => {
    const stored = ownThresholds((p) => Object.assign(p, { enabled: false, autoSuspend: false, autoResume: false }));
    const { puts } = serve(undefined, stored);
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    expect(pauseBox(form)).not.toBeChecked();
    expect(within(form).getByText(/never paused because of load, even when the machine runs out of memory/)).toBeInTheDocument();
    await user.click(pauseBox(form));
    await save(user, form);
    await waitFor(() => expect(puts).toHaveLength(1));
    expect(puts[0]!.policy).toEqual({ ...stored, enabled: true, autoSuspend: true, autoResume: true });
    expect(puts[0]!.policy.critical.forceStop).toBe(false);
  });

  it("turning the pause off takes away only the automatic suspension", async () => {
    const stored = ownThresholds();
    const { puts } = serve(undefined, stored);
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    await user.click(pauseBox(form));
    await save(user, form);
    await waitFor(() => expect(puts).toHaveLength(1));
    expect(puts[0]!.policy).toEqual({ ...stored, autoSuspend: false });
  });

  it("leaves a switched-off policy as it is when the pause is switched on and off again", async () => {
    serve(undefined, ownThresholds((p) => (p.enabled = false)));
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    await user.click(pauseBox(form));
    await user.click(pauseBox(form));
    expect(within(form).queryByText("Unsaved changes")).not.toBeInTheDocument();
  });

  it("shows a force stop that was on and lets it be switched off; the page never offers to turn it on", async () => {
    const { puts } = serve(undefined, ownThresholds((p) => (p.critical.forceStop = true)));
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    const force = within(form).getByRole("checkbox", { name: /Force-stop busy runners/ });
    expect(force).toBeChecked();
    expect(force.closest("details")).toBeNull();
    await user.click(force);
    await save(user, form);
    await waitFor(() => expect(puts).toHaveLength(1));
    expect(puts[0]!.policy.critical.forceStop).toBe(false);
    await waitFor(() => expect(within(form).queryByRole("checkbox", { name: /Force-stop busy runners/ })).not.toBeInTheDocument());
  });

  it("names a refusal about a hidden value, opens the part and offers the standard values", async () => {
    serve(undefined, ownThresholds());
    server.use(
      http.put("/api/runners/n1/resource-policy", () => HttpResponse.json({ error: "validation", field: "policy", message: "policy: thresholds out of order" }, { status: 422 })),
    );
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    await set(user, exact(form, "CPU"), "6");
    await save(user, form);
    expect(await within(form).findByRole("alert")).toHaveTextContent(/thresholds under .Advanced. are out of order/);
    expect(advanced(form)).toHaveAttribute("open");
    await user.click(within(advanced(form)).getByRole("button", { name: "Restore standard values" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Restore" }));
    expect(within(form).queryByRole("alert")).not.toBeInTheDocument();
    expect(exact(form, "CPU")).toHaveValue(6);
  });

  it("holds back a save that a stored hidden value would make the server refuse", async () => {
    const { puts } = serve(undefined, ownThresholds((p) => (p.recovery.cpuBelowPercent = 90)));
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    await set(user, exact(form, "CPU"), "6");
    await save(user, form);
    expect(await within(form).findByRole("alert")).toHaveTextContent(/would come back at a higher CPU use than they pause at/);
    expect(advanced(form)).toHaveAttribute("open");
    expect(puts).toEqual([]);
  });

  it("never sends a limit the server would refuse (KIN-409 AC 1)", async () => {
    serve();
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    // 0.25 GiB is below one runner (512 MiB): the budget goes to the minimum instead.
    await set(user, exact(form, "Memory"), "0.3");
    expect(exact(form, "Memory")).toHaveValue(0.5);
  });

  it("takes the machine's size from the live metrics when the hardware says 0 (KIN-409 review)", async () => {
    serve();
    const sample: NodeMetricsSample = { intervalSec: 15, ageSeconds: 1, cpu: { usagePercent: 62, cores: 16 }, memory: { totalBytes: 16 * GiB, availableBytes: 4 * GiB, swapTotalBytes: 0, swapUsedBytes: 0 } };
    server.use(http.get("/api/runners/n1/metrics", () => json({ ...metrics, hardware: { cores: 0, threads: 0, memoryBytes: 0, cgroupV2: true }, metrics: sample })));
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    await waitFor(() => expect(within(form).getByRole("slider", { name: "Memory" })).toHaveAttribute("max", "16"));
    expect(within(form).getByRole("slider", { name: "CPU" })).toHaveAttribute("max", "16");
  });

  it("saves the limits and the schedule together, and keeps the one that was refused", async () => {
    const { puts } = serve();
    let writes = 0;
    let refuse = true;
    server.use(
      http.put("/api/runners/n1/schedule", async ({ request }) => {
        writes++;
        return refuse ? apiError(422, "validation") : json((await request.json()) as NodeSchedule);
      }),
    );
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    await set(user, exact(form, "CPU"), "6");
    await user.selectOptions(within(form).getByLabelText("After the machine boots"), "stay_off");
    await save(user, form);
    expect(await within(form).findByText(/^The schedule is not saved\..* Everything else is saved\.$/)).toBeInTheDocument();
    expect(within(form).getByLabelText("After the machine boots")).toHaveValue("stay_off");
    expect(exact(form, "CPU")).toHaveValue(6);
    refuse = false;
    await save(user, form);
    await expectStatus("Saved. The machine applies it within seconds.");
    expect([puts.length, writes]).toEqual([1, 2]); // what is saved is not sent again
  });

  it("skips the memory budget stop below one runner's minimum (KIN-409 review)", async () => {
    serve();
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    const memory = within(form).getByRole("slider", { name: "Memory" });
    await user.click(memory);
    await user.keyboard("{Home}");
    expect(memory).toHaveAttribute("aria-valuetext", "No limit");
    await user.keyboard("{ArrowRight}");
    expect(memory).toHaveAttribute("aria-valuetext", "0.5 GiB");
    await user.keyboard("{ArrowLeft}");
    expect(memory).toHaveAttribute("aria-valuetext", "No limit");
  });

  it("edits the schedule with a window across midnight and the boot policy", async () => {
    serve();
    const bodies: unknown[] = [];
    server.use(
      http.put("/api/runners/n1/schedule", async ({ request }) => {
        const b = (await request.json()) as NodeSchedule;
        bodies.push(b);
        return json(b);
      }),
    );
    const user = userEvent.setup();
    const { container } = await renderApp("/machines/n1/policy");
    const form = await screen.findByRole("form", { name: "Resource policy" });
    await user.click(within(form).getByRole("radio", { name: "Only on a schedule" }));
    const tz = within(form).getByLabelText("Time zone");
    await user.clear(tz);
    await fill(user, tz, "Europe/Berlin");
    const window1 = within(form).getByRole("group", { name: "Window 1" });
    for (const d of ["Mon", "Tue", "Wed", "Thu"]) await user.click(within(window1).getByRole("checkbox", { name: d }));
    await user.clear(within(window1).getByLabelText("From"));
    await fill(user, within(window1).getByLabelText("From"), "22:00");
    await user.clear(within(window1).getByLabelText("Until"));
    await fill(user, within(window1).getByLabelText("Until"), "06:00");
    expect(within(window1).getByText("22:00–06:00 runs past midnight: it belongs to the day it starts.")).toBeInTheDocument();
    await user.selectOptions(within(form).getByLabelText("After the machine boots"), "stay_off");
    expect(within(form).getByText(/scheduled start is not instant/)).toBeInTheDocument();
    await expectAccessible(container);
    await user.click(within(form).getByRole("button", { name: "Save changes" }));
    await waitFor(() =>
      expect(bodies).toEqual([{ schedule: { timezone: "Europe/Berlin", windows: [{ days: ["fri"], start: "22:00", stop: "06:00" }] }, onBoot: "stay_off" }]),
    );
  });

  it("refuses a schedule window without days or with an unknown time zone", async () => {
    serve({ schedule: { timezone: "UTC", windows: [{ days: ["mon"], start: "08:00", stop: "18:00" }] }, onBoot: "respect_policy" });
    let puts = 0;
    server.use(http.put("/api/runners/n1/schedule", () => (puts++, json({}))));
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await screen.findByRole("form", { name: "Resource policy" });
    await user.click(within(within(form).getByRole("group", { name: "Window 1" })).getByRole("checkbox", { name: "Mon" }));
    const tz = within(form).getByLabelText("Time zone");
    await user.clear(tz);
    await fill(user, tz, "Mars/Olympus");
    await user.click(within(form).getByRole("button", { name: "Save changes" }));
    expect(await within(form).findByText("Choose at least one day.")).toBeInTheDocument();
    expect(within(form).getByText("Enter a known time zone name, e.g. Europe/Berlin.")).toBeInTheDocument();
    expect(puts).toBe(0);
  });

  it("keeps the budget usable when the schedule cannot be read", async () => {
    serve();
    server.use(http.get("/api/runners/n1/schedule", () => apiError(403, "forbidden")));
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    expect(within(within(form).getByRole("region", { name: "Schedule" })).getByRole("button", { name: "Try again" })).toBeInTheDocument();
    expect(exact(form, "CPU")).toHaveValue(8);
  });

  it("links the editor from the server's policy tab", async () => {
    serve();
    server.use(
      http.get("/api/runners/n1/governor-decisions", () => json({ decisions: [] })),
      http.get("/api/ghrunners", () => json({ runners: [] })),
    );
    await renderApp("/machines/n1?tab=limits");
    expect(await screen.findByRole("link", { name: "Edit policy, budget and schedule" })).toHaveAttribute("href", "/machines/n1/policy");
    // KIN-276: what an Owner sets comes before the thresholds.
    const card = screen.getByRole("region", { name: "Resource policy" });
    expect(within(card).getAllByRole("term").slice(0, 2).map((x) => x.textContent)).toEqual(["CI budget", "Schedule"]);
    expect(within(card).getByText("8 CPU · 12 GiB")).toBeInTheDocument();
    expect(within(card).getByText("Always")).toBeInTheDocument();
  });

  it("shows the editor in Russian", async () => {
    serve();
    const { container } = await renderApp("/machines/n1/policy", "ru");
    expect(await screen.findByRole("heading", { level: 1, name: "Политика ресурсов build-01" })).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("keeps what is typed while the save is on its way", async () => {
    serve();
    let answer = () => {};
    server.use(
      http.put("/api/runners/n1/resource-policy", async ({ request }) => {
        const b = (await request.json()) as NodePolicy;
        await new Promise<void>((resolve) => (answer = resolve));
        return json({ policy: b.policy, budget: b.budget, default: false, updatedAt: "2026-12-01T09:00:00Z" });
      }),
    );
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    const [cpu, memory] = [exact(form, "CPU"), exact(form, "Memory")];
    await set(user, cpu, "6");
    await user.click(within(form).getByRole("button", { name: "Save changes" }));
    await set(user, memory, "10");
    answer();
    await expectStatus("Saved. The machine applies it within seconds.");
    expect(cpu).toHaveValue(6);
    expect(memory).toHaveValue(10);
    expect(within(form).getByText("Unsaved changes")).toBeInTheDocument();
  });

  it("says what a zero means for each value, never \"above Off\" (KIN-587 review)", async () => {
    serve(undefined, ownThresholds((p) => {
      p.suspend.cpuAbovePercent = 0;
      p.suspend.sustainedSec = 0;
      p.recovery.cpuBelowPercent = 0;
      p.recovery.memoryAvailableAbovePercent = 0;
      p.cooldownSec = 0;
    }));
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    expect(within(advanced(form)).getByText(/^Own thresholds saved: CPU not checked, pause at once, and \d+ more$/)).toBeInTheDocument();
    await open(user, form);
    const lines = within(advanced(form)).getAllByRole("listitem").map((x) => x.textContent.replaceAll("\u00a0", " "));
    expect(lines).toContain("Pause when CPU use is above: not checked (standard: 85 %)");
    expect(lines).toContain("Pause after the load holds for: at once (standard: 120 s)");
    // Neither threshold of the CPU is set, so there is no CPU to wait for.
    expect(lines).toContain("Return when CPU use is below: not checked (standard: 50 %)");
    expect(lines).toContain("Return when available memory is above: just above the pause threshold (standard: 30 %)");
    expect(lines).toContain("Time between actions: no wait (standard: 60 s)");
    expect(lines.join()).not.toMatch(/Off|: 0/);
    await user.click(within(form).getByRole("button", { name: "Restore standard values" }));
    expect(within(screen.getByRole("alertdialog")).getByText(/CPU use is above: not checked → 85 %/)).toBeInTheDocument();
  });

  it("says that a return threshold of zero follows the pause threshold (KIN-587 review)", async () => {
    serve(undefined, ownThresholds((p) => (p.recovery.cpuBelowPercent = 0)));
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    expect(within(advanced(form)).getByText(/return on CPU at the pause threshold/)).toBeInTheDocument();
  });

  it("sets the standard check interval when the pause is turned on over a policy without one (KIN-587 review)", async () => {
    const { puts } = serve(undefined, ownThresholds((p) => Object.assign(p, { enabled: false, checkIntervalSec: 0 })));
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    await user.click(pauseBox(form));
    await save(user, form);
    await waitFor(() => expect(puts).toHaveLength(1));
    expect(puts[0]!.policy.checkIntervalSec).toBe(15);
  });

  it("says that nothing can trigger the pause when no threshold is set (KIN-587 review)", async () => {
    serve(undefined, ownThresholds((p) => {
      Object.assign(p.suspend, { cpuAbovePercent: 0, memoryAvailableBelowPercent: 0, minAvailableMemoryBytes: 0, psiMemorySomeAvg60: 0, psiIoFullAvg60: 0 });
      Object.assign(p.critical, { memoryAvailableBelowPercent: 0, minAvailableMemoryBytes: 0 });
      p.disk.minFreeBytes = 0;
    }));
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    expect(pauseBox(form)).toHaveAccessibleDescription(/No threshold is set, so nothing can trigger the pause/);
  });

  it("says that the force stop has no effect while the pause is off (KIN-587 review)", async () => {
    serve(undefined, ownThresholds((p) => (p.critical.forceStop = true)));
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    const force = within(form).getByRole("checkbox", { name: /Force-stop busy runners/ });
    expect(force).not.toHaveAccessibleDescription(/no effect/);
    await user.click(pauseBox(form));
    expect(force).toHaveAccessibleDescription(/Has no effect while the pause under load is off/);
  });

  it("asks again when the thresholds changed on the machine after the restore was confirmed (KIN-587 review)", async () => {
    const { current, puts } = serve(undefined, ownThresholds());
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    await open(user, form);
    await user.click(within(form).getByRole("button", { name: "Restore standard values" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Restore" }));
    current.policy = ownThresholds((p) => (p.suspend.cpuAbovePercent = 60));
    await save(user, form);
    const dialog = await screen.findByRole("alertdialog", { name: "Restore the standard values?" });
    expect(within(dialog).getByText(/CPU use is above: 60 % → 85 %/)).toBeInTheDocument();
    expect(puts).toEqual([]);
    await user.click(within(dialog).getByRole("button", { name: "Restore" }));
    await save(user, form);
    await waitFor(() => expect(puts).toHaveLength(1));
    expect(puts[0]!.policy).toEqual(defaultPolicy());
  });

  it("shows no limit as an empty field that says so; zero and clearing mean the same (KIN-587 review)", async () => {
    const { puts } = serve();
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    const cpu = exact(form, "CPU");
    const slider = cpu.closest<HTMLElement>(".slider")!;
    for (const way of ["clear", "0"]) {
      await set(user, cpu, "6");
      await user.clear(cpu);
      if (way === "0") await fill(user, cpu, "0");
      await user.tab();
      expect(cpu).toHaveValue(null);
      expect(cpu).toHaveAttribute("placeholder", "No limit");
      expect(within(form).getByRole("slider", { name: "CPU" })).toHaveAttribute("aria-valuetext", "No limit");
      expect(await within(slider).findByText("CPU: No limit")).toBeInTheDocument();
      expect(within(slider).queryByText("No limit")).not.toBeInTheDocument();
    }
    await save(user, form);
    await waitFor(() => expect(puts.map((p) => p.budget.cpuMillis)).toEqual([0]));
  });
});
