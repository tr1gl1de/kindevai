import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { NodeMetrics, Runner } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, fill, renderApp } from "../../test/render";

// KIN-232: "Update the program" on the server page and "Update outdated agents" on the list: Owner, confirmation, step-up.
const base: Runner = {
  id: "r1", status: "approved", fingerprint: "SHA256:runner", publicKey: "k", hostname: "build-01", os: "linux", arch: "amd64",
  version: "1.4.0", enrolledAt: "2026-11-24T10:00:00Z", approvedAt: "2026-11-24T10:05:00Z", disabledAt: null, revokedAt: null,
  lastSeenAt: "2026-12-11T10:00:00Z", projects: [], availability: "online", lastHeartbeatAt: "2026-12-11T10:00:00Z",
  capabilities: { os: "linux", arch: "amd64", wsl: false, strictEgress: false, tools: [], reportedAt: "2026-12-11T10:00:00Z",
    commands: ["execution.assign", "agent.update"] },
  agentVersion: "1.4.0", agentStatus: "outdated", controlPlaneVersion: "1.5.0",
};
const legacy: Runner = { ...base, id: "r2", hostname: "old-box", capabilities: { ...base.capabilities!, commands: null } };
const current: Runner = { ...base, id: "r3", hostname: "fresh", agentVersion: "1.5.0", agentStatus: "current" };
const none: NodeMetrics = { sampledAt: null, receivedAt: null, stale: true, metrics: null, hardware: null, history: [] };

function serve(...rs: Runner[]) {
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/runners", () => json(rs)),
    http.get("/api/provisioning/jobs", () => json({ jobs: [] })),
    http.get("/api/ghrunners", () => json({ runners: [] })),
    ...rs.flatMap((r) => [
      http.get(`/api/runners/${r.id}`, () => json(r)),
      http.get(`/api/runners/${r.id}/metrics`, () => json(none)),
      http.get(`/api/runners/${r.id}/budget`, () => json({}, 404)),
      http.get(`/api/runners/${r.id}/resource-policy`, () => json({}, 404)),
      http.get(`/api/runners/${r.id}/governor-decisions`, () => json({ decisions: [] })),
    ]),
  );
}

const stepUpOnce = (scope: string, ok: () => Response) => {
  let posts = 0;
  return {
    count: () => posts,
    handler: () => {
      posts++;
      return posts === 1 ? json({ error: "step_up_required", message: "confirm", scope, methods: ["password"] }, 403) : ok();
    },
  };
};

async function confirmWithPassword(user: ReturnType<typeof userEvent.setup>, action: RegExp) {
  const stepUp = await screen.findByRole("alertdialog", { name: "Confirm it’s you" });
  expect(stepUp).toHaveAccessibleDescription(action);
  await fill(user, screen.getByLabelText("Your password"), "correct horse battery");
  await user.click(screen.getByRole("button", { name: "Confirm with password" }));
}

describe("updating agents from the panel (KIN-232)", () => {
  it("updates one agent after a confirmation and a step-up, then waits for it", async () => {
    serve(base);
    const post = stepUpOnce("agent_update:r1", () => json({ runnerId: "r1", requestId: "q1", from: "1.4.0", to: "1.5.0" }, 202));
    server.use(
      http.post("/api/runners/r1/agent-update", post.handler),
      http.post("/api/auth/step-up", () => json({ status: "granted", scope: "agent_update:r1", method: "password", expiresAt: "2026-12-11T10:05:00Z" })),
    );
    const { container } = await renderApp("/machines/r1");
    const card = await screen.findByRole("region", { name: "Kindevai program" });
    expect(within(card).getByText("This machine runs the Kindevai program 1.4.0; the panel runs 1.5.0.")).toBeInTheDocument();
    const button = within(card).getByRole("button", { name: "Update the program" });
    expect(button).toHaveAccessibleDescription(/checks the SHA-256/);
    await expectAccessible(container);
    const user = userEvent.setup();
    await user.click(button);
    const confirm = await screen.findByRole("alertdialog", { name: "Update the Kindevai program on build-01?" });
    await user.click(within(confirm).getByRole("button", { name: "Update" }));
    await confirmWithPassword(user, /Updating the Kindevai program on a machine/);
    await waitFor(() => expect(post.count()).toBe(2));
    expect(await within(card).findByText(/Updating to 1.5.0/)).toBeInTheDocument();
  });

  it("shows the upgrade command for an agent that cannot update itself", async () => {
    serve(legacy);
    await renderApp("/machines/r2");
    const card = await screen.findByRole("region", { name: "Kindevai program" });
    expect(within(card).queryByRole("button", { name: "Update the program" })).not.toBeInTheDocument();
    expect(within(card).getByText(/install\.sh \| sudo sh -s -- runner --upgrade/)).toBeInTheDocument();
  });

  it("reports a rolled back update, in Russian too", async () => {
    const rolled: Runner = { ...base, capabilities: { ...base.capabilities!, update: { requestId: "q1", version: "1.5.0", from: "1.4.0",
      status: "rolled_back", error: "the new agent did not connect within 2m0s", at: "2026-12-11T10:00:00Z" } } };
    serve(rolled);
    await renderApp("/machines/r1");
    const card = await screen.findByRole("region", { name: "Kindevai program" });
    expect(within(card).getByText(/The update to 1.5.0 was rolled back/)).toHaveTextContent("Reason: the new agent did not connect within 2m0s");
    serve(rolled);
    await renderApp("/machines/r1", "ru");
    expect(await screen.findByText(/Обновление до 1.5.0 откачено/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Обновить программу" })).toBeInTheDocument();
  });

  it("shows no agent card for a current agent without an update", async () => {
    serve(current);
    await renderApp("/machines/r3");
    await screen.findByRole("heading", { level: 1, name: "fresh" });
    expect(screen.queryByRole("region", { name: "Kindevai program" })).not.toBeInTheDocument();
  });

  it("updates every outdated agent that can update itself from the list", async () => {
    serve(base, legacy, current);
    let body: unknown;
    const post = stepUpOnce("agent_update:all", () =>
      json({ results: [{ runnerId: "r1", status: "requested", requestId: "q1", from: "1.4.0", to: "1.5.0" }] }, 202));
    server.use(
      http.post("/api/runners/agent-update", async ({ request }) => {
        body = await request.json();
        return post.handler();
      }),
      http.post("/api/auth/step-up", () => json({ status: "granted", scope: "agent_update:all", method: "password", expiresAt: "2026-12-11T10:05:00Z" })),
    );
    const { container } = await renderApp("/machines");
    const user = userEvent.setup();
    const button = await screen.findByRole("button", { name: "Update the Kindevai program on 1 machine" });
    await expectAccessible(container);
    await user.click(button);
    const confirm = await screen.findByRole("alertdialog", { name: "Update the Kindevai program on 1 machine?" });
    expect(confirm).toHaveTextContent("build-01");
    expect(confirm).not.toHaveTextContent("old-box");
    await user.click(within(confirm).getByRole("button", { name: "Update" }));
    await confirmWithPassword(user, /Updating the Kindevai program on a machine/);
    await waitFor(() => expect(post.count()).toBe(2));
    expect(body).toEqual({ runnerIds: ["r1"] });
    expect(await screen.findByText("Update requested for 1 machine.")).toBeInTheDocument();
  });

  it("offers no bulk update when no agent can take it", async () => {
    serve(legacy, current);
    await renderApp("/machines");
    await screen.findByRole("link", { name: "fresh" });
    expect(screen.queryByRole("button", { name: /Update outdated/ })).not.toBeInTheDocument();
  });

  it("shows an update in progress and refuses a second one (KIN-257)", async () => {
    const running: Runner = { ...base, agentUpdatePending: { requestId: "q1", to: "1.5.0", requestedAt: "2026-12-11T10:00:00Z" } };
    serve(running, legacy);
    const { container } = await renderApp("/machines/r1");
    const card = await screen.findByRole("region", { name: "Kindevai program" });
    expect(within(card).getByText(/Updating to 1.5.0/)).toBeInTheDocument();
    expect(within(card).getByRole("button", { name: "Update the program" })).toBeDisabled();
    await expectAccessible(container);
    serve(running, legacy);
    await renderApp("/machines");
    await screen.findByRole("link", { name: "build-01" });
    expect(screen.queryByRole("button", { name: /Update outdated/ })).not.toBeInTheDocument();
    serve(running);
    await renderApp("/machines/r1", "ru");
    expect(await screen.findByText(/Обновление до 1.5.0/)).toBeInTheDocument();
  });

  it("explains a refusal while another update runs", async () => {
    serve(base);
    server.use(http.post("/api/runners/r1/agent-update", () =>
      json({ error: "agent_update_running", message: "an agent update of this runner is still running" }, 409)));
    await renderApp("/machines/r1");
    const card = await screen.findByRole("region", { name: "Kindevai program" });
    const user = userEvent.setup();
    await user.click(within(card).getByRole("button", { name: "Update the program" }));
    const confirm = await screen.findByRole("alertdialog", { name: "Update the Kindevai program on build-01?" });
    await user.click(within(confirm).getByRole("button", { name: "Update" }));
    expect(await within(card).findByText(/The Kindevai program on this machine is still being updated/)).toBeInTheDocument();
  });
});
