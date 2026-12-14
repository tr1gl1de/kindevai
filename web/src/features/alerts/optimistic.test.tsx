// KIN-161: quick actions show their result at once and roll back, with the reason, when the server refuses.
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { delay, http } from "msw";
import { describe, expect, it } from "vitest";
import type { Alert, Project } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectStatus, renderApp } from "../../test/render";

const alert: Alert = {
  id: "A1",
  kind: "runner_unreachable",
  severity: "warning",
  subject: "r1",
  details: { runnerId: "r1" },
  state: "OPEN",
  occurrences: 1,
  firstSeenAt: "2026-11-25T10:00:00Z",
  lastSeenAt: "2026-11-25T10:20:00Z",
  ackedAt: null,
  closedAt: null,
  canManage: true,
};
const web: Project = { id: "p1", slug: "web", name: "Web", myRole: "owner", createdAt: "2026-11-24T10:00:00Z" };

describe("optimistic quick actions", () => {
  it("shows an acknowledged alert before the server answers, then confirms in a status message", async () => {
    let release = () => {};
    const answered = new Promise<void>((r) => (release = r));
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/alerts", () => json([alert])),
      http.post("/api/alerts/:id/:action", async () => {
        await answered;
        return json({ ...alert, state: "ACKNOWLEDGED" });
      }),
    );
    await renderApp("/alerts");
    const user = userEvent.setup();
    const row = (await screen.findByText("Machine r1 is unreachable (no heartbeats)")).closest("tr")!;
    await user.click(within(row).getByRole("button", { name: /^Acknowledge/ }));
    expect(await within(row).findByText("Acknowledged")).toBeInTheDocument();
    release();
    await expectStatus(/acknowledged/i);
  });

  it("puts the alert back and says why when the action fails", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/alerts", () => json([alert])),
      http.post("/api/alerts/:id/:action", async () => {
        await delay(20);
        return apiError(409, "conflict");
      }),
    );
    await renderApp("/alerts");
    const user = userEvent.setup();
    const row = (await screen.findByText("Machine r1 is unreachable (no heartbeats)")).closest("tr")!;
    await user.click(within(row).getByRole("button", { name: /^More actions/ }));
    await user.click(screen.getByRole("menuitem", { name: "Resolve" }));
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(within(row).getByText("Open")).toBeInTheDocument();
  });

  it("flips the mute switch at once and flips it back when saving fails", async () => {
    let release = () => {};
    const answered = new Promise<void>((r) => (release = r));
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects/p1", () => json(web)),
      http.get("/api/projects/p1/members", () => json([])),
      http.put("/api/notifications/preferences", async () => {
        await answered;
        return apiError(422, "validation", "mutedProjects");
      }),
    );
    await renderApp("/projects/p1");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "More actions for Web" }));
    await user.click(screen.getByRole("menuitem", { name: "Notifications" }));
    const sw = await screen.findByRole("switch", { name: "Mute notifications for this project" });
    expect(sw).not.toBeChecked();
    await user.click(sw);
    expect(sw).toBeChecked();
    release();
    const box = sw.closest<HTMLElement>(".mute-project")!;
    expect(await within(box).findByRole("alert")).toBeInTheDocument();
    expect(sw).not.toBeChecked();
  });
});
