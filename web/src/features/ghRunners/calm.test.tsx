// KIN-682 (epic KIN-671): a GitHub runner shows its state and one action; the rest waits to be asked for.
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { GHRunner, Runner } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";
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
