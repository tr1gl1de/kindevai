import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it, vi } from "vitest";
import type { AuditEvent, AuditPage, Me, Project } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, fill, renderApp } from "../../test/render";

const alpha: Project = { id: "p1", slug: "alpha", name: "Alpha", createdAt: "2026-11-24T10:00:00Z", myRole: "owner" };

const ev = (id: number, kind: string, extra: Partial<AuditEvent> = {}): AuditEvent => ({
  id,
  at: "2026-11-24T10:00:00Z",
  actor: { type: "user", id: "u1", label: "owner" },
  kind,
  ...extra,
});

/** Opens the details of every event (KIN-268); [0] is the header, [n] the n-th event's row and the line under it. */
async function openAll(table: HTMLElement) {
  const user = userEvent.setup();
  for (const b of within(table).getAllByRole("button", { expanded: false })) await user.click(b);
  const [head, ...lines] = within(table).getAllByRole("row");
  return [{ row: head!, facts: head! }, ...Array.from({ length: lines.length / 2 }, (_, i) => ({ row: lines[2 * i]!, facts: lines[2 * i + 1]! }))];
}

describe("audit log (owner)", () => {
  it("names the set filters when the line is too narrow for the fields (KIN-634)", async () => {
    vi.spyOn(HTMLFormElement.prototype, "clientWidth", "get").mockReturnValue(400);
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/audit/kinds", () => json(["user.created"])),
      http.get("/api/audit", () => json<AuditPage>({ events: [], next: null })),
    );
    await renderApp("/audit?project=p1&kind=user.created&actor=carol&from=2026-11-01&to=2026-11-24");
    const button = await screen.findByRole("button", { name: "Filters: 5" });
    await waitFor(() => expect(button).toHaveAccessibleDescription(/^Project: Alpha · Event: .+ · Actor: carol · From: .*2026 · To: .*2026$/));
    vi.restoreAllMocks();
  });

  it("lists events, filters them and loads more", async () => {
    const queries: URLSearchParams[] = [];
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/audit/kinds", () => json(["invitation.accepted", "invitation.created", "user.created", "runner.enrolled"])),
      http.get("/api/audit", ({ request }) => {
        const q = new URL(request.url).searchParams;
        queries.push(q);
        if (q.get("project") === "p1") {
          return json<AuditPage>({ events: [ev(2, "invitation.created", { projectId: "p1", subject: "invitation:i1" })], next: null });
        }
        if (q.get("before") === "2") {
          return json<AuditPage>({ events: [ev(1, "runner.enrolled", { actor: { type: "system", id: "", label: "system" } })], next: null });
        }
        return json<AuditPage>({
          events: [
            ev(3, "invitation.accepted", {
              projectId: "p1",
              actor: { type: "user", id: "u2", label: "carol" },
              details: { role: "member", token: "[redacted]" },
            }),
            ev(2, "user.created", { subject: "user:u2", details: { login: "carol" } }),
          ],
          next: "2",
        });
      }),
    );
    const { container } = await renderApp("/audit");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { level: 1, name: "Audit log" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Audit log" })).toHaveAttribute("href", "/audit");
    const table = await screen.findByRole("table", { name: "Audit log" });
    const rows = within(table).getAllByRole("row");
    expect(rows[1]).toHaveTextContent("Invitation accepted");
    expect(rows[1]).toHaveTextContent("carol");
    expect(rows[1]).toHaveTextContent("Alpha");
    expect(rows[2]).toHaveTextContent("User created");
    expect(rows[2]).toHaveTextContent("Platform");
    // KIN-268: the time keeps one line; the recorded facts open under the row.
    expect(within(rows[1]!).getAllByRole("cell")[0]).toHaveClass("cell-nowrap");
    expect(within(table).queryByText("[redacted]")).not.toBeInTheDocument();
    const toggle = within(rows[1]!).getByRole("button", { name: "Details: Invitation accepted" });
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    toggle.focus();
    await user.keyboard("{Enter}");
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    const facts = document.getElementById(toggle.getAttribute("aria-controls")!)!;
    expect(facts).toHaveTextContent("[redacted]");
    expect(facts).toHaveTextContent("invitation.accepted");
    expect(facts).toHaveAttribute("colspan", "5");
    await expectAccessible(container);
    await user.click(toggle);
    expect(within(table).queryByText("[redacted]")).not.toBeInTheDocument();
    expect(screen.getByText("2 events shown.")).toBeInTheDocument();
    await expectAccessible(container);

    await user.click(screen.getByRole("button", { name: "Load more events" }));
    expect(await screen.findByText("3 events shown.")).toBeInTheDocument();
    expect(within(table).getAllByRole("row")[3]).toHaveTextContent("System");
    expect(within(table).getAllByRole("row")[3]).toHaveTextContent("Machine enrolled");
    expect(screen.queryByRole("button", { name: "Load more events" })).not.toBeInTheDocument();

    const form = screen.getByRole("form", { name: "Filter events" });
    await user.selectOptions(within(form).getByLabelText("Project"), "Alpha");
    await user.selectOptions(within(form).getByLabelText("Event"), "Invitation created");
    await fill(user, within(form).getByLabelText("Actor"), "owner");
    await user.keyboard("{Enter}");
    expect(await screen.findByText("1 event shown.")).toBeInTheDocument();
    const last = queries.at(-1)!;
    expect(last.get("project")).toBe("p1");
    expect(last.get("kind")).toBe("invitation.created");
    expect(last.get("actor")).toBe("owner");

    // The nav link drops the filter from the URL; the form follows the URL.
    await user.click(screen.getByRole("link", { name: "Audit log" }));
    expect(await screen.findByText("3 events shown.")).toBeInTheDocument();
    expect(within(form).getByLabelText("Project")).toHaveValue("");
    expect(within(form).getByLabelText("Actor")).toHaveValue("");
    await user.selectOptions(within(form).getByLabelText("Project"), "Alpha");
    expect(await screen.findByText("1 event shown.")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Clear filters" }));
    expect(await screen.findByText("3 events shown.")).toBeInTheDocument(); // unfiltered pages come back from the cache
    expect(within(form).getByLabelText("Project")).toHaveValue("");
    expect(screen.queryByRole("button", { name: "Clear filters" })).not.toBeInTheDocument();
  });

  it("KIN-635: says once that more events could not be loaded, and keeps the loaded ones", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/audit/kinds", () => json([])),
      http.get("/api/audit", ({ request }) =>
        new URL(request.url).searchParams.get("before") ? apiError(500, "internal") : json<AuditPage>({ events: [ev(2, "user.created")], next: "2" })),
    );
    await renderApp("/audit");
    await userEvent.click(await screen.findByRole("button", { name: "Load more events" }));
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("button", { name: "Load more events" })).toBeEnabled());
    expect(screen.getAllByRole("alert")).toHaveLength(1);
    expect(screen.getByText("1 event shown.")).toBeInTheDocument();
  });

  it("sends the date range as local day bounds and rejects an inverted range", async () => {
    const queries: URLSearchParams[] = [];
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/audit/kinds", () => json([])),
      http.get("/api/audit", ({ request }) => {
        queries.push(new URL(request.url).searchParams);
        return json<AuditPage>({ events: [], next: null });
      }),
    );
    await renderApp("/audit");
    const user = userEvent.setup();
    expect(await screen.findByText("Nothing has been recorded yet.")).toBeInTheDocument();
    const form = screen.getByRole("form", { name: "Filter events" });
    await fill(user, within(form).getByLabelText("From"), "2026-11-24");
    await fill(user, within(form).getByLabelText("To"), "2026-11-20");
    await user.keyboard("{Enter}");
    expect(within(form).getByLabelText("To")).toHaveAccessibleDescription(/not be before/i);
    expect(within(form).getByLabelText("To")).toHaveValue("2026-11-20"); // what was typed stays, and is not sent
    expect(queries.at(-1)!.get("to")).toBeNull();
    await user.clear(within(form).getByLabelText("To"));
    await fill(user, within(form).getByLabelText("To"), "2026-11-24");
    await user.keyboard("{Enter}");
    expect(await screen.findByText("No events match these filters.")).toBeInTheDocument();
    const q = queries.at(-1)!;
    expect(q.get("from")).toBe(new Date(2026, 10, 24).toISOString());
    expect(q.get("to")).toBe(new Date(2026, 10, 25).toISOString());
  });

  it("shows an error with a retry", async () => {
    let fail = true;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/audit/kinds", () => json([])),
      http.get("/api/audit", () => (fail ? apiError(500, "internal") : json<AuditPage>({ events: [ev(1, "user.created")], next: null }))),
    );
    await renderApp("/audit");
    const user = userEvent.setup();
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    fail = false;
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByText("1 event shown.")).toBeInTheDocument();
  });

  it("is translated into Russian", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/audit/kinds", () => json(["user.disabled"])),
      http.get("/api/audit", () => json<AuditPage>({ events: [ev(1, "user.disabled")], next: null })),
    );
    const { container } = await renderApp("/audit", "ru");
    expect(await screen.findByRole("heading", { level: 1, name: "Журнал аудита" })).toBeInTheDocument();
    // The kind filter also lists the label once /api/audit/kinds loads, so look for it in the table only.
    expect(await screen.findByRole("cell", { name: "Пользователь отключён" })).toBeInTheDocument();
    expect(screen.getByText("Показано 1 событие.")).toBeInTheDocument();
    await expectAccessible(container);
  });
});

describe("audit log (non-owner)", () => {
  it("has no audit link or page", async () => {
    const member: Me = { id: "u2", login: "carol", role: "user", mustChangePassword: false };
    server.use(http.get("/api/auth/me", () => json(member)));
    await renderApp("/audit");
    expect(await screen.findByRole("navigation", { name: "Main" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Audit log" })).not.toBeInTheDocument();
    expect(screen.queryByRole("heading", { level: 1, name: "Audit log" })).not.toBeInTheDocument();
  });
  // KIN-46: project, sign-in and setup events have names in both languages; a failed sign-in shows an anonymous actor.
  it.each([
    ["en", ["Project created", "Member role set", "Member removed", "Signed in", "Sign-in failed", "Signed out", "Setup completed"], "Anonymous"],
    ["ru", ["Проект создан", "Роль участника задана", "Участник удалён", "Вход выполнен", "Неудачный вход", "Выход", "Первичная настройка завершена"], "Аноним"],
  ] as const)("names project and sign-in events (%s)", async (lang, labels, anonymous) => {
    const kinds = ["project.created", "project.member_set", "project.member_removed", "auth.login_succeeded",
      "auth.login_failed", "auth.logout", "setup.completed"];
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/audit/kinds", () => json(kinds)),
      http.get("/api/audit", () =>
        json<AuditPage>({
          events: kinds.map((k, i) =>
            ev(i + 1, k, k === "auth.login_failed" ? { actor: { type: "system", id: "anonymous", label: "anonymous" } } : {}),
          ),
          next: null,
        }),
      ),
    );
    await renderApp("/audit", lang);
    for (const label of labels) {
      expect(await screen.findByRole("cell", { name: label })).toBeInTheDocument();
    }
    expect(screen.getByRole("cell", { name: anonymous })).toBeInTheDocument();
  });

  // KIN-48: runner, integration and Telegram events have names in both languages; an unknown kind shows its identifier.
  it.each([
    ["en", ["Machine enrolled", "Machine revoked", "YouTrack connected", "Repository added", "Telegram account linked"]],
    ["ru", ["Машина зарегистрирована", "Машина отозвана", "YouTrack подключён", "Репозиторий добавлен", "Telegram-аккаунт привязан"]],
  ] as const)("names runner and integration events (%s)", async (lang, labels) => {
    const kinds = ["runner.enrolled", "runner.revoked", "integration.youtrack_configured", "integration.repository_added",
      "telegram.linked", "future.something_new"];
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/audit/kinds", () => json(kinds)),
      http.get("/api/audit", () => json<AuditPage>({ events: kinds.map((k, i) => ev(i + 1, k)), next: null })),
    );
    await renderApp("/audit", lang);
    for (const label of labels) {
      expect(await screen.findByRole("cell", { name: label })).toBeInTheDocument();
    }
    expect(screen.getByRole("cell", { name: "future.something_new" })).toBeInTheDocument();
  });
});

// KIN-204: runners, tasks and approvals by name with a link (the ID on hover), reasons translated; unknown refs and
// texts keep the ID or the server's text.
describe("audit log names and reasons (KIN-204)", () => {
  const RUNNER = "3FVEAKSQ4IQEKLM5I7HMS4ZGPU";
  const page: AuditPage = {
    events: [
      ev(4, "workflow.artifact_stored", { actor: { type: "runner", id: RUNNER, label: RUNNER }, subject: "task:T1",
        details: { runnerId: RUNNER } }),
      ev(3, "workflow.merge_held", { actor: { type: "system", id: "", label: "system" }, subject: "task:T1",
        details: { reasonCode: "integrate_dev_not_approved", base: "dev",
          reason: "integrate_dev is not approved: the Owner approves the merge of this plan revision into dev" } }),
      ev(2, "approval.approved", { subject: "approval:A1", details: { reason: "something only the server knows" } }),
      ev(1, "workflow.push_refused", { actor: { type: "runner", id: "GONE", label: "" }, subject: "task:GONE" }),
    ],
    next: null,
    names: { [`runner:${RUNNER}`]: "build-01", "task:T1": "Export CSV", "approval:A1": "Export CSV" },
  };
  const serve = () =>
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/audit/kinds", () => json([])),
      http.get("/api/audit", () => json(page)),
    );

  it.each([
    ["en", "Audit log", "Machine build-01", "Approval: Export CSV",
      "Waiting for the Owner to approve the merge into dev", "Reason"],
    ["ru", "Журнал аудита", "Машина build-01", "Решение: Export CSV",
      "Ждёт, пока владелец одобрит слияние в dev", "Причина"],
  ] as const)("names runners, tasks and approvals and translates reasons (%s)", async (lng, title, runner, approval, reason, reasonKey) => {
    serve();
    const { container } = await renderApp("/audit", lng);
    const table = await screen.findByRole("table", { name: title });
    // The object an event is about is named without opening the row (KIN-268).
    expect(within(table).getAllByRole("link", { name: "Export CSV" })[0]).toHaveAttribute("href", "/tasks/T1");
    const [, stored, held, approved, refused] = await openAll(table);
    // A runner actor by name; its ID stays available on hover.
    const actor = within(stored!.row).getByText(runner);
    expect(actor).toHaveAttribute("title", RUNNER);
    expect(stored!.row).not.toHaveTextContent(RUNNER);
    expect(stored!.facts).not.toHaveTextContent(RUNNER);
    expect(within(stored!.facts).getByRole("link", { name: "build-01" })).toHaveAttribute("href", `/machines/${RUNNER}`);
    // A known reason code is translated; the code itself is not shown.
    expect(held!.facts).toHaveTextContent(reason);
    expect(held!.facts).toHaveTextContent(reasonKey);
    expect(held!.facts).not.toHaveTextContent(/integrate_dev is not approved|reasonCode/);
    expect(within(approved!.row).getByRole("link", { name: approval })).toHaveAttribute("href", "/approvals/A1");
    // Unknown text and unknown objects keep what the server sent.
    expect(approved!.facts).toHaveTextContent("something only the server knows");
    expect(refused!.facts).toHaveTextContent("task:GONE");
    expect(refused!.row).toHaveTextContent("GONE");
    await expectAccessible(container);
  });

  // KIN-268: the log names the card an event is about, so five "Card created" rows tell themselves apart.
  it("names the card of a board event, without a link once it is deleted", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/audit/kinds", () => json([])),
      http.get("/api/audit", () => json<AuditPage>({ events: [
        ev(3, "tracker.issue_created", { subject: "issue:PAY-5", details: { title: "Export CSV" } }),
        ev(2, "tracker.issue_deleted", { subject: "issue:PAY-4", details: { title: "Old card" } }),
        ev(1, "tracker.run_started", { subject: "issue:3FVEAKSQ4IQEKLM5I7HMS4ZGPU" }),
      ], next: null })),
    );
    await renderApp("/audit");
    const [, created, deleted, started] = within(await screen.findByRole("table")).getAllByRole("row");
    expect(within(created!).getByRole("link", { name: "PAY-5" })).toHaveAttribute("href", "/issues/PAY-5");
    expect(created).toHaveTextContent("Export CSV");
    expect(deleted).toHaveTextContent("PAY-4");
    expect(deleted).toHaveTextContent("Old card");
    expect(within(deleted!).queryByRole("link")).not.toBeInTheDocument();
    expect(started).not.toHaveTextContent("3FVEAK");
  });

  it.each([["en", "Token already used"], ["ru", "Токен уже использован"]] as const)(
    "translates a reason that is itself a code (%s)", async (lng, text) => {
      server.use(
        http.get("/api/auth/me", () => json(owner)),
        http.get("/api/projects", () => json([alpha])),
        http.get("/api/audit/kinds", () => json([])),
        http.get("/api/audit", () => json<AuditPage>({ events: [ev(1, "runner.enroll_rejected", {
          actor: { type: "system", id: "anonymous", label: "anonymous" }, details: { reason: "used", hostname: "box" } })], next: null })),
      );
      await renderApp("/audit", lng);
      const table = await screen.findByRole("table");
      expect((await openAll(table))[1]!.facts).toHaveTextContent(text);
    });

  // A code word in another kind's reason is not that code: a disabled account's failed sign-in is not a terminal.
  it("keeps the reason text of kinds that do not write codes", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/audit/kinds", () => json([])),
      http.get("/api/audit", () => json<AuditPage>({ events: [ev(1, "auth.login_failed", {
        actor: { type: "system", id: "anonymous", label: "anonymous" }, details: { reason: "disabled" } })], next: null })),
    );
    await renderApp("/audit");
    const { facts } = (await openAll(await screen.findByRole("table")))[1]!;
    expect(facts).toHaveTextContent("disabled");
    expect(facts).not.toHaveTextContent("terminal");
  });
});
