import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { NodeBudget, NodeMetrics, NodeMetricsSample, NodePolicy, NodeSchedule, Runner } from "../../api/types";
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
const sample: NodeMetricsSample = {
  intervalSec: 15, ageSeconds: 1, cpu: { usagePercent: 62, cores: 16 },
  memory: { totalBytes: 16 * GiB, availableBytes: 4 * GiB, swapTotalBytes: 0, swapUsedBytes: 0 },
};

function serve(schedule: NodeSchedule = { schedule: null, onBoot: "respect_policy" }, withSample = false) {
  const current: NodePolicy = { policy: defaultPolicy(), default: true, budget: { cpuMillis: 8000, memoryBytes: 12 * GiB }, updatedAt: null };
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/runners", () => json([node])),
    http.get("/api/runners/n1", () => json(node)),
    http.get("/api/runners/n1/resource-policy", () => json(current)),
    http.get("/api/runners/n1/budget", () => json(budget)),
    http.get("/api/runners/n1/metrics", () => json(withSample ? { ...metrics, metrics: sample } : metrics)),
    http.get("/api/runners/n1/schedule", () => json(schedule)),
  );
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

describe("server resource policy editor (KIN-220, sliders KIN-409)", () => {
  it("shows the budget, what stays protected, what runners are given and the real recovery margins", async () => {
    serve();
    const { container } = await renderApp("/machines/n1/policy");
    expect(await screen.findByRole("heading", { level: 1, name: "Resource policy of build-01" })).toBeInTheDocument();
    const form = await policyForm();
    expect(exact(form, "CPU")).toHaveValue(8);
    expect(exact(form, "Memory")).toHaveValue(12);
    // 16 threads − 8 CPU budget; 16 GiB of memory − 12 GiB.
    expect(within(form).getByText("8 CPU · 4 GiB")).toBeInTheDocument();
    expect(within(form).getByRole("progressbar", { name: "CPU given to runners" })).toHaveAttribute("aria-valuetext", "4 CPU of 8 CPU (50%)");
    expect(within(form).getByRole("progressbar", { name: "Memory given to runners" })).toHaveAttribute("aria-valuetext", "8 GiB of 12 GiB (67%)");
    const margins = within(form).getByRole("region", { name: "When runners really come back" });
    expect(within(margins).getByText("CPU use below 50%.")).toBeInTheDocument();
    expect(within(margins).getByText(/Free disk space above 12 GiB/)).toBeInTheDocument();
    expect(within(margins).getByText(/Available memory above 4.8 GiB/)).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("has the server's ranges and units on every slider (KIN-409 AC 1, AC 3)", async () => {
    serve();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    const suspend = within(form).getByRole("region", { name: "Suspend runners when" });
    const cpu = within(suspend).getByRole("slider", { name: "CPU use above" });
    expect(cpu).toHaveAttribute("min", "0");
    expect(cpu).toHaveAttribute("max", "100");
    expect(cpu).toHaveAttribute("aria-valuetext", "85 %");
    const sustained = within(suspend).getByRole("slider", { name: "For at least" });
    expect(sustained).toHaveAttribute("max", "86400");
    expect(sustained).toHaveAttribute("aria-valuetext", "120 s");
    expect(within(suspend).getByRole("slider", { name: "Memory pressure above" })).toHaveAttribute("step", "0.5");
    // Sizes end at the machine (16 GiB), CPUs at its threads; 0 is said in words.
    const budgetCpu = within(form).getByRole("slider", { name: "CPU" });
    expect(budgetCpu).toHaveAttribute("max", "16");
    expect(budgetCpu).toHaveAttribute("step", "0.25");
    expect(within(form).getByRole("slider", { name: "Memory" })).toHaveAttribute("max", "16");
    const disk = within(form).getByRole("slider", { name: "Keep free disk space" });
    expect(disk).toHaveAttribute("aria-valuetext", "10 GiB");
    expect(disk).toHaveAttribute("max", "1024");
  });

  it("marks the use now on the thresholds and draws the suspend and resume bands (KIN-409 AC 2)", async () => {
    serve(undefined, true);
    const user = userEvent.setup();
    const { container } = await renderApp("/machines/n1/policy");
    const form = await policyForm();
    const tuning = within(form).getByRole("heading", { level: 2, name: "Fine tuning" }).closest("details")!;
    await user.click(within(tuning).getByRole("heading", { level: 2 }));
    const suspend = within(form).getByRole("region", { name: "Suspend runners when" });
    expect(within(suspend).getByText("CPU use now: 62 %")).toBeInTheDocument();
    expect(within(suspend).getByText("Available now: 25 %")).toBeInTheDocument();
    expect(within(form).getByText("Given to runners now: 4 CPU")).toBeInTheDocument();
    const bands = within(form).getByRole("region", { name: "Suspend and resume bands" });
    expect(within(bands).getByText("Resume below 50%, no change in between, suspend above 85%. Now: 62%.")).toBeInTheDocument();
    expect(within(bands).getByText("Critical below 5%, suspend below 20%, no change in between, resume above 30%. Now: 25%.")).toBeInTheDocument();
    // The bands follow the sliders at once (the preview).
    await set(user, exact(within(form).getByRole("region", { name: "Resume runners when" }), "CPU use below"), "40");
    expect(within(bands).getByText(/^Resume below 40%/)).toBeInTheDocument();
    await expectAccessible(container);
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

  it("takes the machine's size from the live metrics when the hardware says 0 (KIN-409 review)", async () => {
    serve();
    server.use(
      http.get("/api/runners/n1/metrics", () =>
        json({ ...metrics, hardware: { cores: 0, threads: 0, memoryBytes: 0, cgroupV2: true }, metrics: sample }),
      ),
    );
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    await waitFor(() => expect(within(form).getByRole("slider", { name: "Memory" })).toHaveAttribute("max", "16"));
    expect(within(form).getByRole("slider", { name: "CPU" })).toHaveAttribute("max", "16");
    const margins = within(form).getByRole("region", { name: "When runners really come back" });
    expect(within(margins).getByText(/Available memory above 4.8 GiB/)).toBeInTheDocument();
  });

  it("never draws the CPU resume band above the suspend threshold (KIN-409 review)", async () => {
    serve();
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    await set(user, exact(within(form).getByRole("region", { name: "Resume runners when" }), "CPU use below"), "95");
    const bands = within(form).getByRole("region", { name: "Suspend and resume bands" });
    expect(within(bands).getByText(/^Resume below 85%, no change in between, suspend above 85%\./)).toBeInTheDocument();
    // The memory edges come from the margins on this 16 GiB machine: suspend below 20%, resume above 30%.
    expect(within(bands).getByText(/^Critical below 5%, suspend below 20%, no change in between, resume above 30%\./)).toBeInTheDocument();
  });

  it("warns about conflicting thresholds next to the slider and refuses ones the server would reject (AC 3)", async () => {
    serve();
    let puts = 0;
    server.use(http.put("/api/runners/n1/resource-policy", () => (puts++, json({}))));
    const user = userEvent.setup();
    const { container } = await renderApp("/machines/n1/policy");
    const form = await policyForm();
    const recovery = within(form).getByRole("region", { name: "Resume runners when" });
    const recoveryMemory = exact(recovery, "Available memory above");
    // Equal to the suspend threshold (20%): allowed, but a warning under the slider.
    await set(user, recoveryMemory, "20");
    expect(await within(recovery).findByText(/The memory recovery threshold equals the suspend threshold/)).toBeInTheDocument();
    // Below it: an error on the slider, and saving is held back.
    await set(user, recoveryMemory, "10");
    expect(await within(recovery).findByText(/Resuming needs more free memory than suspending/)).toBeInTheDocument();
    expect(recoveryMemory).toHaveAttribute("aria-invalid", "true");
    await set(user, exact(recovery, "CPU use below"), "90");
    expect(within(recovery).getByText(/Resuming needs lower CPU use than suspending/)).toBeInTheDocument();
    await user.click(within(form).getByRole("button", { name: "Save changes" }));
    expect(await screen.findByText("Please fix 2 fields.")).toBeInTheDocument();
    expect(puts).toBe(0);
    await expectAccessible(container);
  });

  it("never sends a value outside the server's range: a typed one moves to the nearest allowed (KIN-409 AC 1)", async () => {
    serve();
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    const suspendCpu = exact(within(form).getByRole("region", { name: "Suspend runners when" }), "CPU use above");
    await set(user, suspendCpu, "101");
    expect(suspendCpu).toHaveValue(100);
    // 0.25 GiB is below one runner (512 MiB), which the server refuses: the budget goes to the minimum instead.
    await set(user, exact(form, "Memory"), "0.3");
    expect(exact(form, "Memory")).toHaveValue(0.5);
    expect(within(form).queryByText(/memory, when set, at least 0.5 GiB/)).not.toBeInTheDocument();
  });

  it("saves the policy and the budget", async () => {
    serve();
    const bodies: unknown[] = [];
    server.use(
      http.put("/api/runners/n1/resource-policy", async ({ request }) => {
        const b = (await request.json()) as NodePolicy;
        bodies.push(b);
        return json({ policy: b.policy, budget: b.budget, default: false, updatedAt: "2026-12-01T09:00:00Z" });
      }),
    );
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    await set(user, exact(form, "CPU"), "6.5");
    // Percentages stay fractional: a PSI threshold of 0.5 must not be rounded to 0 (off).
    await set(user, exact(form, "Memory pressure above"), "0.5");
    await user.click(within(form).getByRole("checkbox", { name: /Resume runners automatically/ }));
    expect(within(form).getByText(/Automatic resume is off/)).toBeInTheDocument();
    await user.click(within(form).getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(bodies).toHaveLength(1));
    expect(bodies[0]).toEqual({ policy: { ...defaultPolicy(), autoResume: false, suspend: { ...defaultPolicy().suspend, psiMemorySomeAvg60: 0.5 } }, budget: { cpuMillis: 6500, memoryBytes: 12 * GiB } });
    await expectStatus("Saved. The machine applies it within seconds.");
  });

  it("resets one slider to its default (KIN-409 AC 2)", async () => {
    serve();
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    const disk = exact(form, "Keep free disk space");
    await set(user, disk, "20");
    await user.click(within(form).getByRole("button", { name: "Reset to 10 GiB: Keep free disk space" }));
    expect(disk).toHaveValue(10);
    // The budget's default is no limit.
    await user.click(within(form).getByRole("button", { name: "Reset to No limit: CPU" }));
    expect(exact(form, "CPU")).toHaveValue(0);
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

  it("puts the budget and the schedule first and keeps the thresholds closed (KIN-276)", async () => {
    serve();
    const user = userEvent.setup();
    const { container } = await renderApp("/machines/n1/policy");
    const form = await policyForm();
    expect(within(form).getAllByRole("heading", { level: 2 }).map((h) => h.textContent)).toEqual(["CI budget", "Schedule", "Automatic management", "Fine tuning"]);
    const tuning = within(form).getByRole("heading", { level: 2, name: "Fine tuning" }).closest("details")!;
    expect(tuning).not.toHaveAttribute("open");
    expect(within(tuning).getByText("Recommended thresholds")).toBeInTheDocument();
    // Killing running jobs is a choice that stays in view, not a threshold.
    expect(within(form).getByRole("checkbox", { name: /Force-stop busy runners/ }).closest("details")).toBeNull();
    const save = within(form).getByRole("button", { name: "Save changes" });
    expect(save.closest(".form-footer")).not.toHaveClass("sticky");
    await set(user, exact(form, "CPU"), "6");
    expect(save.closest(".form-footer")).toHaveClass("sticky");
    expect(within(tuning).getByText("Recommended thresholds")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("opens the fine tuning at a threshold that is wrong", async () => {
    serve();
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    const tuning = within(form).getByRole("heading", { level: 2, name: "Fine tuning" }).closest("details")!;
    await user.click(within(tuning).getByRole("heading", { level: 2 }));
    const recovery = within(form).getByRole("region", { name: "Resume runners when" });
    await set(user, exact(recovery, "CPU use below"), "90");
    expect(within(tuning).getByText("Changed thresholds")).toBeInTheDocument();
    await user.click(within(tuning).getByRole("heading", { level: 2 }));
    await waitFor(() => expect(tuning).not.toHaveAttribute("open"));
    await user.click(within(form).getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(tuning).toHaveAttribute("open"));
    await waitFor(() => expect(within(recovery).getByRole("slider", { name: "CPU use below" })).toHaveFocus());
  });

  it("saves the policy and the schedule together, and keeps the one that was refused", async () => {
    serve();
    const bodies: string[] = [];
    let refuse = true;
    server.use(
      http.put("/api/runners/n1/resource-policy", async ({ request }) => {
        const b = (await request.json()) as NodePolicy;
        bodies.push("policy");
        return json({ policy: b.policy, budget: b.budget, default: false, updatedAt: "2026-12-01T09:00:00Z" });
      }),
      http.put("/api/runners/n1/schedule", async ({ request }) => {
        bodies.push("schedule");
        return refuse ? apiError(422, "validation") : json((await request.json()) as NodeSchedule);
      }),
    );
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    await set(user, exact(form, "CPU"), "6");
    await user.selectOptions(within(form).getByLabelText("After the machine boots"), "stay_off");
    await user.click(within(form).getByRole("button", { name: "Save changes" }));
    expect(await within(form).findByText(/^The schedule is not saved\..* Everything else is saved\.$/)).toBeInTheDocument();
    expect(within(form).queryByText(/The budget and the rules are not saved/)).not.toBeInTheDocument();
    expect(within(form).getByLabelText("After the machine boots")).toHaveValue("stay_off");
    expect(exact(form, "CPU")).toHaveValue(6);
    refuse = false;
    await user.click(within(form).getByRole("button", { name: "Save changes" }));
    await expectStatus("Saved. The machine applies it within seconds.");
    expect(bodies).toEqual(["policy", "schedule", "schedule"]); // what is saved is not sent again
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

  it("does not put old values back over a change made elsewhere", async () => {
    serve();
    const bodies: NodePolicy[] = [];
    server.use(
      http.put("/api/runners/n1/resource-policy", async ({ request }) => {
        const b = (await request.json()) as NodePolicy;
        bodies.push(b);
        return json({ ...b, default: false, updatedAt: "2026-12-01T09:00:00Z" });
      }),
    );
    const user = userEvent.setup();
    const { client } = await renderApp("/machines/n1/policy");
    const form = await policyForm();
    const cpu = exact(form, "CPU");
    await set(user, cpu, "6");
    // Another tab changes the memory budget; this page reads the policy again.
    server.use(http.get("/api/runners/n1/resource-policy", () => json({ policy: defaultPolicy(), default: false, budget: { cpuMillis: 8000, memoryBytes: 10 * GiB }, updatedAt: null })));
    await client.invalidateQueries({ queryKey: ["runners", "n1", "resource-policy"] });
    await waitFor(() => expect(exact(form, "Memory")).toHaveValue(10));
    expect(cpu).toHaveValue(6);
    await user.click(within(form).getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(bodies.map((b) => b.budget)).toEqual([{ cpuMillis: 6000, memoryBytes: 10 * GiB }]));
  });

  it("resets the thresholds and keeps the typed budget", async () => {
    serve();
    const user = userEvent.setup();
    await renderApp("/machines/n1/policy");
    const form = await policyForm();
    const [cpu, suspendCpu] = [exact(form, "CPU"), exact(form, "CPU use above")];
    await set(user, cpu, "6");
    await set(user, suspendCpu, "70");
    expect(within(form).getByText("Changed thresholds")).toBeInTheDocument();
    await user.click(within(form).getByRole("button", { name: "Reset thresholds to defaults" }));
    expect(suspendCpu).toHaveValue(85);
    expect(cpu).toHaveValue(6);
    expect(within(form).getByText("Recommended thresholds")).toBeInTheDocument();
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
    expect(within(card).getByText("8 CPU · 12.9 GB")).toBeInTheDocument();
    expect(within(card).getByText("Always")).toBeInTheDocument();
  });

  it("shows the editor in Russian", async () => {
    serve();
    const { container } = await renderApp("/machines/n1/policy", "ru");
    expect(await screen.findByRole("heading", { level: 1, name: "Политика ресурсов build-01" })).toBeInTheDocument();
    await expectAccessible(container);
  });
});
