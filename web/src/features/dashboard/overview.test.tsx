import { cleanup, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { Me, Runner, RunnerAvailability, RunnerStatus } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";

const runner = (id: string, status: RunnerStatus, availability: RunnerAvailability): Runner => ({
  id, status, availability, fingerprint: "SHA256:x", publicKey: "k", hostname: id, os: "linux", arch: "amd64", version: "0.1.0",
  enrolledAt: "2026-11-24T10:00:00Z", approvedAt: null, disabledAt: null, revokedAt: null, lastSeenAt: null, projects: [],
  lastHeartbeatAt: null, capabilities: null,
});

const signedIn = (me: Me = owner) => server.use(http.get("/api/auth/me", () => json(me)));

describe("runners card on the overview", () => {
  it("shows live counts of online, unreachable and waiting-for-approval runners", async () => {
    signedIn();
    server.use(
      http.get("/api/runners", () =>
        json([
          runner("a", "approved", "online"),
          runner("b", "approved", "online"),
          runner("c", "approved", "unreachable"),
          runner("d", "pending", "never_connected"),
          runner("e", "revoked", "unreachable"), // gone for good: not counted
          runner("f", "disabled", "online"),
        ]),
      ),
    );
    const { container } = await renderApp("/");
    const card = await screen.findByRole("region", { name: "Runners" });
    const counts = await within(card).findByRole("list", { name: "Runner counts" });
    expect(within(counts).getByText("2 online")).toBeInTheDocument();
    expect(within(counts).getByText("1 unreachable")).toBeInTheDocument();
    expect(within(counts).getByText("1 waiting for approval")).toBeInTheDocument();
    expect(within(card).queryByText(/No runners/)).not.toBeInTheDocument();
    expect(within(card).getByRole("link", { name: "Open runners" })).toHaveAttribute("href", "/runners");
    await expectAccessible(container);
  });

  it("says so when no runner is enrolled and links to adding one", async () => {
    signedIn();
    await renderApp("/");
    const card = await screen.findByRole("region", { name: "Runners" });
    expect(await within(card).findByText(/No runners enrolled yet/)).toBeInTheDocument();
    expect(within(card).getByRole("link", { name: "Add a runner" })).toHaveAttribute("href", "/runners");
  });

  it("shows an error with retry", async () => {
    signedIn();
    server.use(http.get("/api/runners", () => apiError(500, "internal")));
    await renderApp("/");
    const card = await screen.findByRole("region", { name: "Runners" });
    expect(await within(card).findByRole("alert")).toBeInTheDocument();
    expect(within(card).getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });

  it("is in Russian too", async () => {
    signedIn();
    server.use(http.get("/api/runners", () => json([runner("a", "approved", "online"), runner("d", "pending", "never_connected")])));
    await renderApp("/", "ru");
    const card = await screen.findByRole("region", { name: "Раннеры" });
    expect(await within(card).findByText("1 в сети")).toBeInTheDocument();
    expect(within(card).getByText("0 недоступно")).toBeInTheDocument();
    expect(within(card).getByText("1 ждёт одобрения")).toBeInTheDocument();
  });

  it("is not shown to members, who cannot see runners", async () => {
    signedIn({ ...owner, role: "user" });
    await renderApp("/");
    expect(await screen.findByRole("heading", { level: 1, name: "Overview" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Runners" })).not.toBeInTheDocument();
  });
});

describe("first merged change (KIN-162)", () => {
  const done = (id: string, updatedAt: string) => ({
    id, projectId: "p1", title: `Task ${id}`, state: "COMPLETED", planRevision: 1, createdAt: updatedAt, updatedAt,
    time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: true },
  });

  it("celebrates once with Kibi, links to the first merged task and stays dismissed", async () => {
    window.localStorage.clear();
    signedIn();
    let asked = "";
    server.use(
      http.get("/api/tasks", ({ request }) => {
        asked = new URL(request.url).searchParams.get("state") ?? "";
        return json({ tasks: [done("t2", "2026-12-03T10:00:00Z"), done("t1", "2026-12-02T10:00:00Z")], total: { ms: 0, status: "none" } });
      }),
    );
    const { container, unmount } = await renderApp("/");
    const card = await screen.findByRole("region", { name: "Your first change is merged" });
    expect(asked).toBe("COMPLETED");
    expect(card.querySelector("svg.kibi")).toHaveAttribute("data-mood", "success");
    // Several merged tasks: the list of them rather than a guessed first one.
    expect(within(card).getByRole("link", { name: "Open completed tasks" })).toHaveAttribute("href", "/tasks?state=COMPLETED");
    await expectAccessible(container);
    await userEvent.setup().click(within(card).getByRole("button", { name: "Got it" }));
    expect(screen.queryByRole("region", { name: "Your first change is merged" })).not.toBeInTheDocument();
    unmount();
    await renderApp("/");
    expect(await screen.findByRole("heading", { level: 1, name: "Overview" })).toBeInTheDocument();
    await screen.findByText("0 projects");
    expect(screen.queryByRole("region", { name: "Your first change is merged" })).not.toBeInTheDocument();
    window.localStorage.clear();
  });

  it("stays away until something is merged, and is in Russian too", async () => {
    window.localStorage.clear();
    signedIn();
    server.use(http.get("/api/tasks", () => json({ tasks: [], total: { ms: 0, status: "none" } })));
    await renderApp("/");
    await screen.findByText("0 projects");
    expect(screen.queryByRole("region", { name: "Your first change is merged" })).not.toBeInTheDocument();
    server.use(http.get("/api/tasks", () => json({ tasks: [done("t1", "2026-12-02T10:00:00Z")], total: { ms: 0, status: "none" } })));
    cleanup();
    await renderApp("/", "ru");
    const card = await screen.findByRole("region", { name: "Первое изменение влито" });
    expect(within(card).getByRole("link", { name: "Открыть задачу" })).toHaveAttribute("href", "/tasks/t1");
    window.localStorage.clear();
  });
});
