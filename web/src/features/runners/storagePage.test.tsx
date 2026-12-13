import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { Me, RunnerOutputStorage, StorageForecast, StorageMachineDetail, StorageOverview, StorageVolume } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";

const GB = 1e9;
const none: StorageForecast = { state: "insufficient_data", windowDays: 7, growthBytesPerDay: 0, daysTo85: null, daysTo90: null };
const vol = (v: Partial<StorageVolume>): StorageVolume => ({
  role: "workspaces", mountOrVolumeId: "/", path: "/var/lib/kindevai-runner", totalBytes: 100 * GB, availableBytes: 38 * GB,
  freeBytes: 40 * GB, usedPercent: 62, level: "ok", diskHeavyAllowed: true, stale: false, lastReportedAt: "2026-11-24T12:00:00Z",
  forecast7d: { state: "ok", windowDays: 7, growthBytesPerDay: 2 * GB, daysTo85: 12, daysTo90: 14 },
  forecast30d: { ...none, windowDays: 30, state: "not_needed" }, ...v,
});

const cpVolume = vol({ role: "data", path: "/data", usedPercent: 20, availableBytes: 80 * GB, forecast7d: none });
const wslVolumes = [vol({}), vol({ role: "windows_host", mountOrVolumeId: "/mnt/c", path: "/mnt/c", usedPercent: 91, level: "high" })];

const overview: StorageOverview = {
  generatedAt: "2026-11-24T12:00:00Z",
  thresholds: { warningPercent: 75, highPercent: 85, criticalPercent: 95, minHeadroomBytes: 2147483648 },
  machines: [
    { id: "control-plane", kind: "control_plane", name: "", availability: "online", lastHeartbeatAt: null, diskHeavyAllowed: true,
      volumes: [cpVolume] },
    { id: "r1", kind: "runner", name: "wsl-box", status: "approved", availability: "online", lastHeartbeatAt: "2026-11-24T12:00:00Z",
      diskHeavyAllowed: true, volumes: wslVolumes },
  ],
};

const hours = (n: number, from: number, to: number) =>
  Array.from({ length: n }, (_, i) => ({
    at: new Date(Date.parse("2026-11-24T12:00:00Z") - (n - 1 - i) * 3_600_000).toISOString(),
    totalBytes: 100 * GB,
    usedBytes: Math.round((from + ((to - from) * i) / Math.max(1, n - 1)) * GB),
  }));

const detail = (id: string, days: 7 | 30): StorageMachineDetail => {
  const m = overview.machines.find((x) => x.id === id)!;
  return {
    ...m, days,
    history: id === "r1" ? { workspaces: hours(days * 24, 50, 62), windows_host: [] } : { data: hours(3, 19, 20) },
    consumers: id === "r1"
      ? { measuredAt: "2026-11-24T06:00:00Z", items: [
          { category: "repos", bytes: 2 * GB, entries: 900, partial: false },
          { category: "workspaces", bytes: 31 * GB, entries: 1_000_000, partial: true },
          { category: "container_cache", bytes: 12 * GB, entries: 40, partial: false },
        ] }
      : null,
  };
};

const output: RunnerOutputStorage = {
  usedBytes: 970 * 2 ** 20, limitBytes: 2 ** 30, usedPercent: 94.7, state: "high", outputRetentionDays: 14, eventRetentionDays: 30,
  dropsWindowHours: 24, droppedEvents: 5, lastDroppedAt: "2026-11-24T10:00:00Z",
  drops: [
    { runnerId: "r1", stepId: "step-7", fence: 2, events: 4, lastAt: "2026-11-24T10:00:00Z" },
    { runnerId: "gone", stepId: "step-3", fence: 1, events: 1, lastAt: "2026-11-24T09:00:00Z" },
  ],
};

const signedIn = (me: Me = owner) => server.use(http.get("/api/auth/me", () => json(me)));

function serveStorage(seen: string[] = []) {
  server.use(
    http.get("/api/storage/overview", () => json({ ...overview, runnerOutput: output })),
    http.get("/api/storage/machines/:id", ({ params, request }) => {
      const days = new URL(request.url).searchParams.get("days") === "30" ? 30 : 7;
      seen.push(`${String(params.id)}?${days}`);
      return json(detail(String(params.id), days));
    }),
  );
}

/** KIN-279: what a machine's row opens. */
async function openMachine(name: string, label = "History") {
  await userEvent.click(await screen.findByRole("button", { name: `${label}: ${name}` }));
  return screen.getByRole("region", { name });
}

describe("Infrastructure → Storage page", () => {
  it("is one row per machine with its fullest disk; nothing else is read until a row opens", async () => {
    signedIn();
    const seen: string[] = [];
    serveStorage(seen);
    const { container } = await renderApp("/infrastructure/storage");
    const table = await screen.findByRole("table", { name: "Storage" });
    const rows = within(table).getAllByRole("row").slice(1);
    expect(rows).toHaveLength(2);
    expect(rows[0]).toHaveTextContent(/Kindevai server.*Data directory: 20% used · 80 GB free of 100 GB.*OK.*Not enough data for a forecast/);
    // The Windows volume is the worst one, not the runner's own.
    expect(rows[1]).toHaveTextContent(/wsl-box.*Online.*Windows volume.*91% used.*Cleanup recommended.*90% full in about 14 days/);
    expect(screen.queryByRole("img", { name: /Used space/ })).not.toBeInTheDocument();
    expect(seen).toEqual([]);
    await expectAccessible(container);
    await openMachine("wsl-box");
    await waitFor(() => expect(seen).toEqual(["r1?7"]));
  });

  it("draws no chart without a history and no table without a forecast", async () => {
    signedIn();
    serveStorage();
    const d = detail("control-plane", 7);
    server.use(
      http.get("/api/storage/machines/control-plane", () =>
        json({ ...d, history: { data: hours(1, 19, 19) }, volumes: [{ ...cpVolume, forecast30d: none }] })),
    );
    await renderApp("/infrastructure/storage");
    const cp = await openMachine("Kindevai server");
    expect(await within(cp).findByText("No history yet")).toBeInTheDocument();
    expect(within(cp).getByText("No forecast yet: it takes a few days of measurements.")).toBeInTheDocument();
    expect(within(cp).queryByRole("img")).not.toBeInTheDocument();
    expect(within(cp).queryByRole("table")).not.toBeInTheDocument();
  });

  it("is linked from the capacity on the overview", async () => {
    signedIn();
    serveStorage();
    await renderApp("/");
    const card = await screen.findByRole("region", { name: "Capacity" });
    await userEvent.click(await within(card).findByRole("link", { name: "Disks" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Storage" })).toBeInTheDocument();
  });

  it("shows every machine with the history chart, all volumes, forecast details and space consumers", async () => {
    signedIn();
    serveStorage();
    const { container } = await renderApp("/infrastructure/storage");
    const wsl = await openMachine("wsl-box");
    expect(within(wsl).getByRole("link", { name: "Open the machine" })).toHaveAttribute("href", "/machines/r1");

    const ws = await within(wsl).findByRole("region", { name: "Workspaces" });
    const chart = within(ws).getByRole("img", { name: /Used space of Workspaces over the last 7 days: from 50% to 62%/ });
    expect(chart).toBeInTheDocument();
    expect(within(ws).getByText("62% used")).toBeInTheDocument();
    expect(within(ws).getByRole("progressbar", { name: "Workspaces" })).toHaveAttribute("value", "62");
    expect(within(ws).getByText(/38 GB free of 100 GB/)).toBeInTheDocument();
    const forecast = within(ws).getByRole("table", { name: "Forecast" });
    expect(within(forecast).getByRole("row", { name: /Last 7 days.*\+2 GB per day.*in about 12 days.*in about 14 days/ })).toBeInTheDocument();
    expect(within(forecast).getByRole("row", { name: /Last 30 days.*No forecast needed/ })).toBeInTheDocument();
    // The data behind the chart as a table: one row per day.
    const data = within(ws).getByRole("table", { name: /Daily values/ });
    expect(within(data).getAllByRole("row").length).toBeGreaterThanOrEqual(8);

    const win = within(wsl).getByRole("region", { name: /Windows volume/ });
    expect(within(win).getByText("Cleanup recommended")).toBeInTheDocument();
    expect(within(win).getByText("No history yet")).toBeInTheDocument();

    const consumers = within(wsl).getByRole("table", { name: /Space consumers/ });
    const rows = within(consumers).getAllByRole("row").slice(1);
    expect(rows.map((r) => r.textContent)).toEqual([
      expect.stringMatching(/Workspaces and working copies.*at least 31 GB.*1,000,000/),
      expect.stringMatching(/Container caches.*12 GB/),
      expect.stringMatching(/Repositories.*2 GB/),
    ]);

    const cp = await openMachine("Kindevai server");
    expect(await within(cp).findByRole("img", { name: /Data directory/ })).toBeInTheDocument();
    expect(within(cp).queryByRole("table", { name: /Space consumers/ })).not.toBeInTheDocument();
    await expectAccessible(container);
  });

  // KIN-59: usage against the limit, the retention settings and the recent "output dropped" occurrences.
  it("shows the runner output storage with its limit, retention settings and recently dropped output", async () => {
    signedIn();
    serveStorage();
    const { container } = await renderApp("/infrastructure/storage");
    const sec = await screen.findByRole("region", { name: "Output of agents and checks" });
    expect(within(sec).getByRole("progressbar", { name: "Output of agents and checks" })).toHaveAttribute("value", "95");
    expect(within(sec).getByText("Near the limit")).toBeInTheDocument();
    expect(within(sec).getByText("1.1 GB (1024 MiB)")).toBeInTheDocument();
    expect(within(sec).getByText("--runner-output-limit-mb")).toBeInTheDocument();
    expect(within(sec).getByText("14 days after the run finished")).toBeInTheDocument();
    expect(within(sec).getByText("30 days after the run finished")).toBeInTheDocument();
    expect(within(sec).getByText(/5 output events were dropped in the last 24 h/)).toBeInTheDocument();
    const drops = within(sec).getByRole("table", { name: "Output dropped in the last 24 h" });
    const [, first, second] = within(drops).getAllByRole("row") as [HTMLElement, HTMLElement, HTMLElement];
    expect(within(first).getByRole("rowheader", { name: "wsl-box" })).toBeInTheDocument();
    expect(within(first).getByText("step-7")).toBeInTheDocument();
    expect(within(first).getByText("4")).toBeInTheDocument();
    expect(within(second).getByRole("rowheader", { name: "gone" })).toBeInTheDocument(); // a runner no longer listed
    await expectAccessible(container);
  });

  it("shows the agent artifacts stored against their quota", async () => {
    signedIn();
    serveStorage(); // the machine sections load their details too
    server.use(http.get("/api/storage/overview", () =>
      json({ ...overview, agentArtifacts: { usedBytes: 512 * 2 ** 20, files: 3, quotaBytes: 2 * 2 ** 30 } })));
    const { container } = await renderApp("/infrastructure/storage");
    const sec = await screen.findByRole("region", { name: "Files from agents" });
    expect(within(sec).getByRole("progressbar", { name: "Files from agents" })).toHaveAttribute("value", "25");
    expect(within(sec).getByText(/in 3 files/)).toBeInTheDocument();
    expect(within(sec).getByText("--artifacts-quota-mb")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("shows agent artifacts without a quota in Russian", async () => {
    signedIn();
    serveStorage(); // the machine sections load their details too
    server.use(http.get("/api/storage/overview", () =>
      json({ ...overview, agentArtifacts: { usedBytes: 1000, files: 1, quotaBytes: 0 } })));
    await renderApp("/infrastructure/storage", "ru");
    const sec = await screen.findByRole("region", { name: "Файлы от агентов" });
    expect(within(sec).queryByRole("progressbar")).not.toBeInTheDocument();
    expect(within(sec).getByText(/1 файл, без квоты/)).toBeInTheDocument();
  });

  it("says when no runner output was dropped", async () => {
    signedIn();
    server.use(http.get("/api/storage/overview", () =>
      json({ ...overview, machines: [], runnerOutput: { ...output, state: "ok", usedPercent: 1, droppedEvents: 0, lastDroppedAt: null, drops: [] } })));
    await renderApp("/infrastructure/storage");
    const sec = await screen.findByRole("region", { name: "Output of agents and checks" });
    expect(within(sec).getByText("No output was dropped in the last 24 h.")).toBeInTheDocument();
    expect(within(sec).queryByRole("table")).not.toBeInTheDocument();
  });

  it("switches the history window to 30 days", async () => {
    signedIn();
    const seen: string[] = [];
    serveStorage(seen);
    await renderApp("/infrastructure/storage");
    const wsl = await openMachine("wsl-box");
    await within(wsl).findByRole("img", { name: /last 7 days/ });
    await userEvent.click(screen.getByRole("radio", { name: "30 days" }));
    expect(await within(wsl).findByRole("img", { name: /last 30 days/ })).toBeInTheDocument();
    expect(seen).toContain("r1?30");
  });

  it("breaks the repos category down per repository mirror (KIN-168)", async () => {
    signedIn();
    serveStorage();
    const d = detail("r1", 7);
    const mirrors = [{ repository: "acme/old", bytes: 300e6, partial: true }, { repository: "acme/api", bytes: 100e6, partial: false }];
    server.use(http.get("/api/storage/machines/r1", () => json({ ...d, consumers: { ...d.consumers!, mirrors } })));
    await renderApp("/infrastructure/storage");
    const wsl = await openMachine("wsl-box");
    const table = await within(wsl).findByRole("table", { name: /Repository mirrors/ });
    expect(within(table).getAllByRole("rowheader").map((c) => c.textContent)).toEqual(["acme/old", "acme/api"]);
    expect(within(table).getByText("at least 300 MB")).toBeInTheDocument();
  });

  it("explains how to allow measuring space consumers on a runner that never measured", async () => {
    signedIn();
    serveStorage();
    server.use(http.get("/api/storage/machines/r1", () => json({ ...detail("r1", 7), consumers: null })));
    await renderApp("/infrastructure/storage");
    const wsl = await openMachine("wsl-box");
    expect(await within(wsl).findByText(/ai-runner run --measure-space/)).toBeInTheDocument();
  });

  it("shows an error with retry for a machine whose details cannot be loaded", async () => {
    signedIn();
    serveStorage();
    server.use(http.get("/api/storage/machines/r1", () => apiError(500, "internal")));
    await renderApp("/infrastructure/storage");
    const wsl = await openMachine("wsl-box");
    expect(await within(wsl).findByRole("alert")).toBeInTheDocument();
    expect(within(wsl).getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });

  it("shows an empty state before any metrics and an error when the list fails", async () => {
    signedIn();
    await renderApp("/infrastructure/storage");
    expect(await screen.findByRole("heading", { level: 2, name: "No storage metrics yet" })).toBeInTheDocument();
  });

  it("shows an error with retry when the machine list fails", async () => {
    signedIn();
    server.use(http.get("/api/storage/overview", () => apiError(500, "internal")));
    await renderApp("/infrastructure/storage");
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });

  it("is in Russian too", async () => {
    signedIn();
    serveStorage();
    await renderApp("/infrastructure/storage", "ru");
    expect(await screen.findByRole("heading", { level: 1, name: "Хранилище" })).toBeInTheDocument();
    const wsl = await openMachine("wsl-box", "История");
    expect(await within(wsl).findByRole("table", { name: /Потребители места/ })).toBeInTheDocument();
    expect(within(wsl).getByText("Рабочие каталоги и копии")).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: "30 дней" })).toBeInTheDocument();
    const sec = screen.getByRole("region", { name: "Вывод агентов и проверок" });
    expect(within(sec).getByText("Близко к лимиту")).toBeInTheDocument();
    expect(within(sec).getByText("14 дней после завершения запуска")).toBeInTheDocument();
    expect(within(sec).getByRole("table", { name: "Вывод, отброшенный за последние 24 ч" })).toBeInTheDocument();
  });

  it("is not available to members", async () => {
    signedIn({ ...owner, role: "user" });
    await renderApp("/infrastructure/storage");
    await waitFor(() => expect(screen.queryByRole("heading", { level: 1, name: "Storage" })).not.toBeInTheDocument());
    expect(await screen.findByRole("heading", { level: 1 })).toBeInTheDocument();
  });
});
