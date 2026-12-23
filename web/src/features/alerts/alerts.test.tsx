import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { Alert, ApprovalDetail, Me, NotificationPreferences } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, renderApp, fullText } from "../../test/render";
import type { TelegramLaunch } from "../telegram/webapp";
import { en } from "../../i18n/locales/en";
import { ru } from "../../i18n/locales/ru";

const alice: Me = { id: "u2", login: "alice", role: "user", mustChangePassword: false };

const runner: Alert = {
  id: "A1",
  kind: "runner_unreachable",
  severity: "warning",
  subject: "r1",
  details: { runnerId: "r1" },
  state: "OPEN",
  occurrences: 3,
  firstSeenAt: "2026-11-25T10:00:00Z",
  lastSeenAt: "2026-11-25T10:20:00Z",
  ackedAt: null,
  closedAt: null,
  canManage: true,
};
const disk: Alert = {
  ...runner,
  id: "A2",
  kind: "storage_level",
  severity: "critical",
  subject: "m1/data",
  details: { usedPercent: "96" },
  occurrences: 1,
  projectId: "p1",
  projectName: "Alpha",
};

describe("alert center", () => {
  // KIN-59: the Control Plane's runner output storage is full.
  it("describes the runner output storage alert in English and Russian", async () => {
    const full: Alert = { ...runner, id: "A9", kind: "runner_output_full", subject: "control-plane",
      details: { limitBytes: "1073741824", limitMiB: "1024" } };
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/alerts", () => json([full])));
    const { unmount } = await renderApp("/alerts");
    expect(await screen.findByText("Storage for agent output is full: new output is dropped")).toBeInTheDocument();
    unmount();
    await renderApp("/alerts", "ru");
    expect(await screen.findByText("Хранилище вывода агентов заполнено: новый вывод отбрасывается")).toBeInTheDocument();
  });

  // KIN-83: a held CLI names the CLI, the runner, the cause and the Owner's action.
  it("describes a held CLI in English and Russian", async () => {
    const held: Alert = { ...runner, id: "A8", kind: "cli_held", severity: "critical", subject: "claude @ r1",
      details: { runnerId: "r1", agent: "claude", cause: "auth", strikes: "3", parked: "false" } };
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/alerts", () => json([held])));
    const { unmount } = await renderApp("/alerts");
    expect(await screen.findByText(
      "Claude Code on machine r1: Logged out. Fix it on the machine, then mark it ready on the Agents page")).toBeInTheDocument();
    unmount();
    await renderApp("/alerts", "ru");
    expect(await screen.findByText(
      "Claude Code на машине r1: Нет входа. Исправьте на машине и отметьте готовым на странице «Агенты»")).toBeInTheDocument();
  });

  // KIN-142: a used-up CLI window names the CLI, the runner, the window and its reset (in the user's locale).
  it("describes a CLI usage limit alert in English and Russian", async () => {
    const hit: Alert = { ...runner, id: "A7", kind: "cli_usage_limit_hit", subject: "claude @ r1",
      details: { runnerId: "r1", cli: "claude", window: "five_hour", resetsAt: "2026-12-07T17:00:00Z", usedPercent: "100" } };
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/alerts", () => json([hit])));
    const { unmount } = await renderApp("/alerts");
    expect(await screen.findByText(
      fullText(/^Claude Code on machine r1 used up its 5-hour limit window until .+; steps go to other machines or AI programs$/))).toBeInTheDocument();
    unmount();
    await renderApp("/alerts", "ru");
    expect(await screen.findByText(
      fullText(/^Claude Code на машине r1 исчерпал окно лимита 5\s+часов до .+; шаги идут на другие машины или программы ИИ$/))).toBeInTheDocument();
  });

  // KIN-179: the text names runners and tasks (the list's names), not raw IDs; an unknown id stays as it is.
  it("names runners and tasks instead of their IDs, in English and Russian", async () => {
    const named: Alert[] = [
      { ...runner, names: { r1: "build-01" } },
      { ...disk, details: { machineId: "m1", role: "workspaces", usedPercent: "91" }, subject: "m1/workspaces", names: { m1: "anna-macbook" } },
      { ...runner, id: "A3", kind: "task_blocked", subject: "T1", details: { reason: "ci" }, names: { T1: "Fix login" } },
      { ...runner, id: "A4", kind: "cli_held", subject: "claude @ r1", details: { runnerId: "r1", agent: "claude", cause: "auth" }, names: { r1: "build-01" } },
      { ...runner, id: "A5", subject: "r9", names: {} },
    ];
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/alerts", () => json(named)));
    const { unmount } = await renderApp("/alerts");
    expect(await screen.findByText(fullText("Machine build-01 is unreachable (no heartbeats)"))).toBeInTheDocument();
    const diskText = screen.getByText(fullText("Disk anna-macbook/workspaces is 91% full"));
    // KIN-186: the hostname breaks after its "/" only, never at its hyphen.
    expect(Array.from(diskText.querySelectorAll(".name-part"), (p) => p.textContent)).toEqual(["anna-macbook/", "workspaces"]);
    // KIN-186: the reason is a label, never its code.
    expect(screen.getByText("Task “Fix login”: waiting for a person to settle CI or the merge into dev")).toBeInTheDocument();
    expect(screen.getByText(fullText(/^Claude Code on machine build-01: Logged out/))).toBeInTheDocument();
    expect(screen.getByText("Machine r9 is unreachable (no heartbeats)")).toBeInTheDocument();
    unmount();
    await renderApp("/alerts", "ru");
    expect(await screen.findByText(fullText("Машина build-01 недоступна (нет сигналов связи)"))).toBeInTheDocument();
    expect(screen.getByText("Задача «Fix login»: ждёт, пока человек решит с CI или слиянием в dev")).toBeInTheDocument();
  });

  it("lists active alerts with severity and acknowledges one", async () => {
    let action = "";
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/alerts", () => json(action ? [{ ...runner, state: "ACKNOWLEDGED" }, disk] : [runner, disk])),
      http.post("/api/alerts/:id/:action", ({ params }) => {
        action = `${String(params.id)}/${String(params.action)}`;
        return json({ ...runner, state: "ACKNOWLEDGED" });
      }),
    );
    const { container } = await renderApp("/alerts");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { level: 1, name: "Waiting for you" })).toBeInTheDocument();
    const row = (await screen.findByText("Machine r1 is unreachable (no heartbeats)")).closest("tr")!;
    expect(within(row).getByText("Warning")).toBeInTheDocument();
    expect(within(row).getByText("Platform")).toBeInTheDocument();
    expect(within(row).getByText("Seen 3 times")).toBeInTheDocument();
    const diskRow = screen.getByText(fullText("Disk m1/data is 96% full")).closest("tr")!;
    expect(within(diskRow).getByText("Critical")).toBeInTheDocument();
    expect(within(diskRow).getByText("Alpha")).toBeInTheDocument();
    const nav = screen.getByRole("navigation", { name: "Main" });
    expect(within(nav).getByRole("link", { name: /^Waiting.* 2 items$/ })).toBeInTheDocument();
    await expectAccessible(container);

    // KIN-186: one visible action (the next step of the alert's lifecycle), the rest in its "…" menu.
    expect(within(row).getAllByRole("button").map((b) => b.getAttribute("aria-label") ?? b.textContent)).toEqual([
      "Acknowledge: Machine r1 is unreachable (no heartbeats)",
      "More actions: Machine r1 is unreachable (no heartbeats)",
    ]);
    await user.click(within(row).getByRole("button", { name: /^More actions/ }));
    expect(screen.getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["Resolve", "Dismiss"]);
    await user.keyboard("{Escape}");
    await user.click(within(row).getByRole("button", { name: "Acknowledge: Machine r1 is unreachable (no heartbeats)" }));
    await expectStatus("Alert acknowledged.");
    expect(action).toBe("A1/acknowledge");
    await waitFor(() => expect(within(row).queryByRole("button", { name: /^Acknowledge/ })).not.toBeInTheDocument());
    expect(within(row).getByText("Acknowledged")).toBeInTheDocument();
  });

  it("shows project alerts read-only to a member and explains errors", async () => {
    server.use(
      http.get("/api/auth/me", () => json(alice)),
      http.get("/api/alerts", () => json([{ ...disk, canManage: false }])),
    );
    await renderApp("/alerts");
    const row = (await screen.findByText(fullText("Disk m1/data is 96% full"))).closest("tr")!;
    expect(within(row).queryByRole("button")).not.toBeInTheDocument();
  });

  it("describes the KIN-60 alert sources", async () => {
    const make = (id: string, kind: string, subject: string, details: Record<string, string>): Alert => ({
      ...runner,
      id,
      kind,
      subject,
      details,
    });
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/alerts", () =>
        json([
          make("E1", "egress_check_failed", "r1", { code: "egress_ip_mismatch" }),
          make("C1", "ci_failed", "acme/shop#7", { conclusion: "failure" }),
          make("I1", "integration_circuit_open", "youtrack", {}),
          make("T1", "task_blocked", "t9", { reason: "runner" }),
          make("Y1", "youtrack_write_failed", "KIN-7", { code: "unauthorized", taskId: "t9" }),
        ]),
      ),
    );
    await renderApp("/alerts");
    // KIN-186: codes are shown as labels, never raw.
    const cell = (text: string) => screen.getByText(fullText(text));
    expect(await screen.findByText(/^Machine r1: egress check failed/)).toBeInTheDocument();
    cell("Machine r1: egress check failed (the egress IP is not the expected one)");
    cell("CI failed on acme/shop#7 (checks failed)");
    expect(screen.getByText("Integration youtrack is failing: calls suspended")).toBeInTheDocument();
    expect(screen.getByText("Task “t9”: waiting for a machine")).toBeInTheDocument();
    cell("YouTrack write-back to KIN-7 failed (YouTrack refused the integration token)");
  });

  it("reports a failed action", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/alerts", () => json([runner])),
      http.post("/api/alerts/A1/resolve", () => apiError(403, "forbidden")),
    );
    await renderApp("/alerts");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: /^More actions/ }));
    await user.click(screen.getByRole("menuitem", { name: "Resolve" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/permission/i);
  });

  it("shows an empty state and works in Russian", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    const first = await renderApp("/alerts");
    expect(await screen.findByText("No active alerts.")).toBeInTheDocument();
    first.unmount();
    server.use(http.get("/api/alerts", () => json([disk])));
    await renderApp("/alerts", "ru");
    expect(await screen.findByRole("heading", { level: 1, name: "Ждут вас" })).toBeInTheDocument();
    expect(await screen.findByText(fullText("Диск m1/data заполнен на 96%"))).toBeInTheDocument();
    expect(screen.getByText("Критично")).toBeInTheDocument();
  });
});

describe("notification preferences", () => {
  it("turns a notification type off and picks the language", async () => {
    let saved: unknown;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/notifications/preferences", () =>
        json<NotificationPreferences>({ language: "en", disabled: [], types: ["approval_requested", "alert_raised", "task_finished"], telegramLinked: true }),
      ),
      http.put("/api/notifications/preferences", async ({ request }) => {
        saved = await request.json();
        return json({ ...(saved as object), types: ["approval_requested", "alert_raised", "task_finished"], telegramLinked: true });
      }),
    );
    const { container } = await renderApp("/account/notifications");
    const user = userEvent.setup();
    await screen.findByRole("heading", { level: 1 });
    const section = screen.getByRole("main");
    const box = await within(section).findByRole("checkbox", { name: "New or escalated alerts" });
    expect(box).toBeChecked();
    const save = within(section).getByRole("button", { name: "Save notifications" });
    expect(save).not.toHaveClass("primary"); // nothing to save yet
    await user.click(box);
    expect(save).toHaveClass("primary");
    await user.selectOptions(within(section).getByLabelText("Notification language"), "ru");
    await user.click(within(section).getByRole("button", { name: "Save notifications" }));
    await expectStatus("Notification settings saved.");
    // The muted list was not touched: it is left out, so the server keeps it (a mute from another tab survives).
    expect(saved).toEqual({ language: "ru", disabled: ["alert_raised"] });
    await expectAccessible(container);
  });

  // KIN-145: every type the server knows, with a one-line hint, and the projects the user muted.
  it("lists every lifecycle type with a hint and unmutes a project from the account page", async () => {
    const all = ["approval_requested", "alert_raised", "task_finished", "task_pr_opened", "task_merged", "task_needs_input",
      "task_blocked", "artifact_returned"] as NotificationPreferences["disabled"];
    let saved: unknown;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([{ id: "p1", slug: "alpha", name: "Alpha", myRole: "owner", createdAt: "2026-11-24T10:00:00Z" }])),
      http.get("/api/notifications/preferences", () =>
        json<NotificationPreferences>({ language: "en", disabled: ["task_merged"], types: all, telegramLinked: true,
          mutedProjects: ["p1", "gone"] }),
      ),
      http.put("/api/notifications/preferences", async ({ request }) => {
        saved = await request.json();
        return json({ ...(saved as object), types: all, telegramLinked: true });
      }),
    );
    const { container } = await renderApp("/account/notifications");
    const user = userEvent.setup();
    await screen.findByRole("heading", { level: 1 });
    const section = screen.getByRole("main");
    const types = await within(section).findByRole("group", { name: "Send me in Telegram" });
    expect(await within(types).findAllByRole("checkbox")).toHaveLength(8);
    for (const name of ["A pull request was opened", "Work was merged into dev", "A task needs your input", "A task stopped or a card is blocked",
      "The agent returned files"]) {
      expect(within(types).getByRole("checkbox", { name })).toBeInTheDocument();
    }
    const merged = within(types).getByRole("checkbox", { name: "Work was merged into dev" });
    expect(merged).not.toBeChecked();
    expect(merged).toHaveAccessibleDescription("The task's pull request was merged into dev.");

    const muted = within(section).getByRole("group", { name: "Muted projects" });
    expect(await within(muted).findByRole("checkbox", { name: "Alpha" })).toBeChecked();
    expect(within(muted).getByRole("checkbox", { name: "gone" })).toBeChecked(); // a project the user left: its id
    await user.click(within(muted).getByRole("checkbox", { name: "Alpha" }));
    await user.click(within(section).getByRole("button", { name: "Save notifications" }));
    await expectStatus("Notification settings saved.");
    expect(saved).toEqual({ language: "en", disabled: ["task_merged"], mutedProjects: ["gone"] });
    await expectAccessible(container);
  });

  it("explains how to mute a project when none is muted, in Russian", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    await renderApp("/account/notifications", "ru");
    await screen.findByRole("heading", { level: 1 });
    const section = screen.getByRole("main");
    expect(screen.getByRole("heading", { name: "Уведомления" })).toBeInTheDocument(); // once, not a second time above the form
    expect(await within(section).findByText("Заглушённых проектов нет. Заглушить проект можно на его странице.")).toBeInTheDocument();
    // No Telegram yet: the page leads to where it is linked (it used to say "above").
    expect(within(section).getByRole("link", { name: "Привязать Telegram на странице «Безопасность»" })).toHaveAttribute("href", "/account/security");
  });
});

describe("Telegram deep links", () => {
  const launch = (startParam: string): TelegramLaunch => ({ initData: "query_id=x&hash=abc", startParam, languageCode: "en" });

  it("opens the approval from a notification after the Mini App sign-in, where deciding happens", async () => {
    const detail = {
      approval: { id: "AP1", projectId: "p1", projectName: "Alpha", taskId: "t1", taskTitle: "Add billing", planRevision: 1,
        planHash: "1".repeat(64), scope: "execute", reason: "plan", paths: [], risk: "L2", findings: [], state: "pending",
        requestedAt: "2026-11-25T10:00:00Z", decidedAt: null },
      task: { id: "t1", title: "Add billing", state: "AWAITING_APPROVAL", planRevision: 1 },
      revision: { number: 1, hash: "1".repeat(64), risk: "L2", createdBy: "planner", createdAt: "2026-11-25T10:00:00Z",
        plan: { summary: "s", risk: "L2", maxParallel: 1, steps: [], tests: [], contracts: [], migrations: [], docs: [] } },
      previous: null, changes: [], related: [], canDecide: true,
    } as unknown as ApprovalDetail;
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/approvals/AP1", () => json(detail)));
    await renderApp("/", "en", launch("approval_AP1"));
    expect(await screen.findByRole("heading", { level: 1, name: "Add billing" })).toBeInTheDocument();
  });

  it("opens the alert center from an alert notification", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/alerts", () => json([runner])));
    await renderApp("/", "en", launch("alert_A1"));
    expect(await screen.findByRole("heading", { level: 1, name: "Waiting for you" })).toBeInTheDocument();
  });
});

// KIN-164 (WCAG 2.5.3 Label in Name): a row action's accessible name names the alert, and starts with the words the
// button shows, so a speech user can say what they see.
describe("alert row action names", () => {
  it.each([
    ["en", en],
    ["ru", ru],
  ] as const)("contain the visible label (%s)", (_, messages) => {
    const a = messages.alerts as Record<string, string>;
    const actions = Object.keys(a).filter((k) => /^action_[a-z]+$/.test(k) && `${k}_label` in a);
    expect(actions.length).toBeGreaterThan(0);
    for (const k of actions) expect(`${k}: ${a[`${k}_label`]!.toLowerCase()}`).toContain(a[k]!.toLowerCase());
  });
});
