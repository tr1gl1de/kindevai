// KIN-682 (epic KIN-671): a GitHub runner shows its state and one action; the rest waits to be asked for.
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { GHRunner, Runner } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, fill, renderApp } from "../../test/render";
import { ghRunner } from "./fixtures";

const node: Runner = {
  id: "n1", status: "approved", fingerprint: "SHA256:x", publicKey: "k", hostname: "build-01", os: "linux", arch: "amd64", version: "0.1.0",
  enrolledAt: "2026-11-24T10:00:00Z", approvedAt: "2026-11-24T10:00:00Z", disabledAt: null, revokedAt: null,
  lastSeenAt: "2026-12-01T08:59:00Z", projects: [], availability: "online", lastHeartbeatAt: "2026-12-01T08:59:00Z", capabilities: null,
};
const lost = ghRunner({ id: "g1", name: "kdv-build01-a", nodeId: "n1", actual: "failed", reason: "repo_unavailable", registration: "lost", installationSuspended: true });

function serve(r: GHRunner) {
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/runners", () => json([node])),
    http.get("/api/ghrunners", () => json({ runners: [r] })),
    http.get("/api/ghrunners/:id", () => json(r)),
    http.get("/api/ghrunners/:id/logs", () => json({ pending: false, data: "", truncated: false, at: null })),
    http.get("/api/runners/:id/governor-decisions", () => json({ decisions: [] })),
  );
}

describe("KIN-682 criterion 1: the list's technical facts open under the row", () => {
  it("keeps priority and the last change out of the columns", async () => {
    serve(ghRunner({ id: "g1", name: "kdv-build01-a", nodeId: "n1", priority: 37 }));
    await renderApp("/github-runners");
    const row = (await screen.findByRole("link", { name: "kdv-build01-a" })).closest("tr")!;
    const headers = screen.getAllByRole("columnheader").map((h) => h.textContent ?? "");
    expect(headers.filter((h) => /Priority|Changed/.test(h))).toEqual([]);
    await userEvent.setup().click(within(row).getByRole("button", { name: /Details: kdv-build01-a/ }));
    const more = within(row.nextElementSibling as HTMLElement);
    expect(more.getByText("Priority")).toBeInTheDocument();
    expect(more.getByText("37")).toBeInTheDocument();
  });
});

describe("KIN-682 criterion 2: one badge per runner, every other state keeps its word", () => {
  it("does so in the list", async () => {
    serve(lost);
    await renderApp("/github-runners");
    const row = (await screen.findByRole("link", { name: "kdv-build01-a" })).closest("tr")!;
    expect(row.querySelectorAll(".badge")).toHaveLength(1);
    expect(within(row).getByText("App suspended")).toBeInTheDocument();
    expect(within(row).getByText("Registration lost")).toBeInTheDocument();
    expect(within(row).getByText("Failed")).toBeInTheDocument();
  });

  it("does so beside the runner's title", async () => {
    serve(lost);
    const { container } = await renderApp("/github-runners/g1");
    await screen.findByRole("heading", { level: 1, name: "kdv-build01-a" });
    expect(container.querySelectorAll(".page-head .badge")).toHaveLength(1);
    expect(container.querySelector(".page-head")).toHaveTextContent("Registration lost");
  });
});

describe("KIN-682 review: a failure leads, on the list and on the page alike", () => {
  const blocked = { installationSuspended: true } as const;
  it.each([
    ["lost, failed and blocked", { actual: "failed", registration: "lost", ...blocked }, "Registration lost", "danger", ["App suspended", "Failed"]],
    ["failed and blocked", { actual: "failed", ...blocked }, "Failed", "danger", ["App suspended"]],
    ["offline and blocked", { actual: "offline", ...blocked }, "Offline", "danger", ["App suspended"]],
    ["blocked alone", { actual: "idle", ...blocked }, "App suspended", "warning", ["Idle"]],
  ] as const)("%s", async (_, over, badge, tone, words) => {
    serve(ghRunner({ id: "g1", name: "kdv-build01-a", nodeId: "n1", ...over }));
    const list = await renderApp("/github-runners");
    const row = (await screen.findByRole("link", { name: "kdv-build01-a" })).closest("tr")!;
    const check = (scope: Element) => {
      const badges = scope.querySelectorAll(".badge");
      expect(badges).toHaveLength(1);
      expect(badges[0]).toHaveTextContent(badge);
      expect(badges[0]).toHaveClass(`tone-${tone}`);
      for (const w of words) expect(within(scope as HTMLElement).getByText(w)).toBeInTheDocument();
    };
    check(row);
    list.unmount();
    const { container } = await renderApp("/github-runners/g1");
    await screen.findByRole("heading", { level: 1, name: "kdv-build01-a" });
    check(container.querySelector(".page-head")!);
  });
});

describe("KIN-682 review: sorting by priority and by the last change stays", () => {
  const two = [
    ghRunner({ id: "g1", name: "kdv-build01-a", nodeId: "n1", priority: 90, reportedAt: "2026-12-01T08:00:00Z" }),
    ghRunner({ id: "g2", name: "kdv-build01-b", nodeId: "n1", priority: 10, reportedAt: "2026-12-01T09:00:00Z" }),
  ];
  const names = () => screen.getAllByRole("link", { name: /^kdv-/ }).map((l) => l.getAttribute("aria-label"));

  it.each([
    ["Priority, ascending", ["kdv-build01-b", "kdv-build01-a"]],
    ["Priority, descending", ["kdv-build01-a", "kdv-build01-b"]],
    ["Last change, descending", ["kdv-build01-b", "kdv-build01-a"]],
  ])("offers %s without a column", async (option, order) => {
    serve(two[0]!);
    server.use(http.get("/api/ghrunners", () => json({ runners: two })));
    const user = userEvent.setup();
    const { container } = await renderApp("/github-runners");
    await screen.findByRole("link", { name: "kdv-build01-a" });
    const select = screen.getByRole("combobox", { name: "Sort by" });
    await user.selectOptions(select, option);
    expect(select).toHaveDisplayValue(option);
    expect(names()).toEqual(order);
    expect(screen.getAllByRole("columnheader").filter((h) => h.hasAttribute("aria-sort"))).toEqual([]);
    expect(screen.queryByRole("columnheader", { name: /Priority|Changed/ })).not.toBeInTheDocument();
    await expectAccessible(container);
  });
});

describe("KIN-682 review: the fold behind \"More settings\"", () => {
  const open = async () => {
    const user = userEvent.setup();
    await renderApp("/github-runners/g1");
    const settings = await screen.findByRole("region", { name: "Settings of this runner" });
    const more = within(settings).getByText("More settings").closest("details")!;
    await user.click(within(settings).getByText("More settings"));
    return { user, settings, more };
  };

  it.each([
    ["Priority", "Priority: exact value", "80", "Save priority", { priority: 80 }],
    ["Wait on stop", "Drain timeout: exact value", "15", "Save wait", { drainTimeoutSec: 900 }],
  ])("opens again for a refused %s save, which sent only that field", async (title, field, typed, save, sent) => {
    serve(ghRunner({ id: "g1", name: "kdv-build01-a", nodeId: "n1" }));
    let answer!: () => void;
    const held = new Promise<void>((r) => (answer = r));
    const bodies: unknown[] = [];
    server.use(
      http.patch("/api/ghrunners/:id", async ({ request }) => {
        bodies.push(await request.json());
        await held;
        return apiError(409, "operation_in_progress");
      }),
    );
    const { user, settings, more } = await open();
    const line = within(settings).getByRole("heading", { level: 3, name: title }).closest("details")!;
    await user.click(within(settings).getByRole("heading", { level: 3, name: title }));
    const exact = within(line).getByRole("spinbutton", { name: field });
    await user.clear(exact);
    await fill(user, exact, typed);
    await user.tab();
    await user.click(within(line).getByRole("button", { name: save }));
    await user.click(within(settings).getByText("More settings"));
    await waitFor(() => expect(more).not.toHaveAttribute("open"));
    answer();
    await waitFor(() => expect(more).toHaveAttribute("open"));
    expect(bodies).toEqual([{ ...sent, confirmOversubscription: false }]);
  });

  it("folds how the schedule works", async () => {
    serve(ghRunner({ id: "g1", name: "kdv-build01-a", nodeId: "n1" }));
    const user = userEvent.setup();
    await renderApp("/github-runners/g1");
    const settings = await screen.findByRole("region", { name: "Settings of this runner" });
    await user.click(within(settings).getByRole("heading", { level: 3, name: "Schedule" }));
    const how = within(settings).getByText("How the schedule works").closest("details")!;
    expect(how).not.toHaveAttribute("open");
    expect(within(how).getByText(/A scheduled start is not instant/)).toBeInTheDocument();
  });
});

describe("KIN-682 criterion 1 (owner): only the essential settings are on screen", () => {
  it("keeps priority and the wait on stop behind a quiet disclosure that says their values", async () => {
    serve(ghRunner({ id: "g1", name: "kdv-build01-a", nodeId: "n1", priority: 30 }));
    const user = userEvent.setup();
    const { container } = await renderApp("/github-runners/g1");
    const settings = await screen.findByRole("region", { name: "Settings of this runner" });
    const line = (title: string) => within(settings).getByRole("heading", { level: 3, name: title }).closest("details")!;
    const more = within(settings).getByText("More settings").closest("details")!;
    expect(more).not.toHaveAttribute("open");
    expect(more).toContainElement(line("Priority"));
    expect(more).toContainElement(line("Wait on stop"));
    expect(more).not.toContainElement(line("Limits"));
    expect(more).not.toContainElement(line("Schedule"));
    expect(more.querySelector("summary")).toHaveTextContent("Priority 30 · Wait on stop 60 min");
    await user.click(within(settings).getByText("More settings"));
    expect(more).toHaveAttribute("open");
    await expectAccessible(container);
  });
});
