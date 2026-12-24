import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { CLIUsageSnapshot, Runner, RunnerUsage } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, renderApp } from "../../test/render";

// KIN-143: CLI usage limits on the runner page and in the machines list (Owner).
const inMin = (m: number) => new Date(Date.now() + m * 60_000).toISOString();
const runner: Runner = {
  id: "r1", status: "approved", fingerprint: "SHA256:x", publicKey: "k", hostname: "wsl-box", os: "linux", arch: "amd64",
  version: "0.1.0", enrolledAt: "2026-12-01T10:00:00Z", approvedAt: "2026-12-01T10:00:00Z", disabledAt: null, revokedAt: null,
  lastSeenAt: "2026-12-07T10:00:00Z", projects: [], availability: "online", lastHeartbeatAt: "2026-12-07T10:00:00Z",
  capabilities: null, usage: [],
};
const claude: CLIUsageSnapshot = {
  cli: "claude", account: "", status: "allowed_warning", source: "stream", observedAt: inMin(-2), receivedAt: inMin(-2),
  ageSeconds: 120, stale: false, nearLimit: true, heldUntil: null,
  windows: [
    { kind: "five_hour", usedPercent: 68, resetsAt: inMin(134), windowMinutes: 300, state: "ok" },
    { kind: "seven_day", usedPercent: 83, resetsAt: inMin(3 * 24 * 60), windowMinutes: 10080, state: "ok" },
    { kind: "seven_day_opus", usedPercent: 96, resetsAt: inMin(3 * 24 * 60), windowMinutes: 10080, state: "high" },
  ],
};
const codex: CLIUsageSnapshot = {
  cli: "codex", account: "plus", status: "allowed", source: "rollout", observedAt: inMin(-190), receivedAt: inMin(-190),
  ageSeconds: 3 * 3600 + 600, stale: true, nearLimit: false, heldUntil: null,
  windows: [{ kind: "primary", usedPercent: 99, resetsAt: inMin(30), windowMinutes: 300, state: "high" }],
};
const usage = (snapshots: CLIUsageSnapshot[]): RunnerUsage => ({
  generatedAt: new Date().toISOString(), staleAfterSeconds: 1800, highPercent: 90, refreshMinSeconds: 300, snapshots,
});

function ownerServer(snapshots: CLIUsageSnapshot[]) {
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/runners", () => json([{ ...runner, usage: snapshots }])),
    http.get("/api/runners/r1", () => json({ ...runner, usage: snapshots })),
    http.get("/api/runners/r1/usage", () => json(usage(snapshots))),
  );
}

describe("CLI limits on the runner page (KIN-143)", () => {
  it("shows a card per CLI with an accessible bar per window, reset time, badge, source and age", async () => {
    ownerServer([claude, codex]);
    const { container } = await renderApp("/machines/r1?tab=limits");
    const card = await screen.findByRole("region", { name: "Limits of AI programs" });
    const cc = await within(card).findByRole("region", { name: "Claude Code" });
    const five = within(cc).getByRole("progressbar", { name: "5-hour" });
    expect(five).toHaveAttribute("value", "68");
    expect(five).toHaveAttribute("aria-valuetext", "68%");
    expect(within(cc).getByRole("progressbar", { name: "Weekly" })).toHaveAttribute("aria-valuetext", "83%");
    expect(within(cc).getByRole("progressbar", { name: "Weekly · Opus" })).toHaveAttribute("value", "96");
    expect(within(cc).getByText(/^resets in 2 hr 1[34] min \(.+\)$/)).toBeInTheDocument();
    // The worst window decides the badge (≥ 95%: almost used up); colour is never alone — the badge says it.
    expect(within(cc).getByText("Almost used up")).toBeInTheDocument();
    expect(within(cc).getByText(/From recent runs · Updated 2 min ago/)).toBeInTheDocument();
    expect(container.querySelector(".usage-cli:not(.stale) .meter-danger")).not.toBeNull();
    expect(container.querySelector(".usage-cli:not(.stale) .meter-warning")).not.toBeNull();

    // Stale data is greyed and says how old it is instead of alarming.
    const cx = within(card).getByRole("region", { name: "Codex" });
    expect(cx.closest(".usage-cli")).toHaveClass("stale");
    expect(within(cx).getByText("Stale — last seen 3 hr ago")).toBeInTheDocument();
    expect(within(cx).getByText(/Subscription: plus/)).toBeInTheDocument();
    expect(within(cx).getByRole("progressbar", { name: "Short-term limit" }).closest(".meter")).toHaveClass("meter-muted");
    await expectAccessible(container);
  });

  it("explains an empty state", async () => {
    ownerServer([]);
    await renderApp("/machines/r1?tab=limits");
    const card = await screen.findByRole("region", { name: "Limits of AI programs" });
    expect(await within(card).findByRole("heading", { name: "No limit data yet — it appears after the next run" })).toBeInTheDocument();
  });

  it("asks the runner to refresh and then waits out the cooldown, also when the server says it is too soon", async () => {
    ownerServer([claude]);
    let calls = 0;
    server.use(
      http.post("/api/runners/r1/usage/refresh", () => {
        calls++;
        return calls === 1 ? json({ clis: ["claude", "codex"] }, 202) : apiError(429, "refresh_too_soon");
      }),
    );
    await renderApp("/machines/r1?tab=limits");
    const user = userEvent.setup();
    const button = await screen.findByRole("button", { name: "Refresh" });
    expect(button).toHaveAccessibleDescription("Asks the machine for fresh numbers, at most once in 5 min per program.");
    await user.click(button);
    await expectStatus("Refresh requested. New numbers arrive with the machine's next heartbeat.");
    expect(await screen.findByText("Refresh available in 5 min")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Refresh" })).toBeDisabled();
    expect(calls).toBe(1);
  });

  it("takes the cooldown from Retry-After when the refresh comes too soon", async () => {
    ownerServer([claude]);
    server.use(
      http.post("/api/runners/r1/usage/refresh", () =>
        new Response(JSON.stringify({ error: "refresh_too_soon" }), { status: 429, headers: { "Retry-After": "125", "Content-Type": "application/json" } }),
      ),
    );
    await renderApp("/machines/r1?tab=limits");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Refresh" }));
    expect(await screen.findByText("Refresh available in 3 min")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Refresh" })).toBeDisabled();
  });

  it("speaks Russian", async () => {
    ownerServer([claude]);
    await renderApp("/machines/r1?tab=limits", "ru");
    const card = await screen.findByRole("region", { name: "Лимиты программ ИИ" });
    expect(await within(card).findByRole("progressbar", { name: "5 часов" })).toHaveAttribute("aria-valuetext", expect.stringMatching(/^68\s%$/));
    expect(within(card).getByText("Почти исчерпан")).toBeInTheDocument();
    expect(within(card).getByText(/^сброс через 2 ч 1[34] мин \(.+\)$/)).toBeInTheDocument();
    expect(within(card).getByRole("button", { name: "Обновить" })).toBeInTheDocument();
  });
});

describe("CLI limits in the machines list (KIN-143)", () => {
  it("shows the highest fresh window as a small bar with its figure; no data reads as such", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/runners/enrollment-tokens", () => json([])),
      http.get("/api/runners", () =>
        json([{ ...runner, usage: [claude, codex] }, { ...runner, id: "r2", hostname: "mac-mini", usage: [] }]),
      ),
    );
    await renderApp("/machines");
    await screen.findByRole("heading", { level: 1, name: "Machines" });
    const main = screen.getByRole("main");
    const row = (await within(main).findByRole("link", { name: "wsl-box" })).closest("tr")!;
    const bar = within(row).getByRole("progressbar", { name: "Highest limit of an AI program: Weekly · Opus of Claude Code" });
    expect(bar).toHaveAttribute("aria-valuetext", "96%");
    expect(within(row).getByText("96%")).toBeInTheDocument();
    const mac = within(main).getByRole("link", { name: "mac-mini" }).closest("tr")!;
    expect(within(mac).getByText("No limit data")).toBeInTheDocument();
  });

  it("never hides a rejected CLI behind another CLI's higher figure", async () => {
    const calm: CLIUsageSnapshot = { ...claude, status: "allowed", windows: [{ ...claude.windows[0]!, usedPercent: 70 }] };
    const rejected: CLIUsageSnapshot = { ...claude, cli: "codex", status: "rejected", windows: [{ ...claude.windows[0]!, usedPercent: 60 }] };
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/runners/enrollment-tokens", () => json([])),
      http.get("/api/runners", () => json([{ ...runner, usage: [calm, rejected] }])),
    );
    await renderApp("/machines");
    await screen.findByRole("heading", { level: 1, name: "Machines" });
    const main = screen.getByRole("main");
    const row = (await within(main).findByRole("link", { name: "wsl-box" })).closest("tr")!;
    expect(within(row).getByRole("progressbar", { name: /of Codex$/ })).toHaveAttribute("aria-valuetext", "100%");
  });
});
