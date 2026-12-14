import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { MirrorPrune, Runner, RunnerMirrors } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, fill, renderApp } from "../../test/render";

// KIN-168: per-repository mirror disk usage on the runner page and the Owner's "prune unused mirrors".
const MB = 1e6;
const runner: Runner = {
  id: "r1", status: "approved", fingerprint: "SHA256:x", publicKey: "k", hostname: "wsl-box", os: "linux", arch: "amd64",
  version: "0.1.0", enrolledAt: "2026-12-01T10:00:00Z", approvedAt: "2026-12-01T10:00:00Z", disabledAt: null, revokedAt: null,
  lastSeenAt: "2026-12-07T10:00:00Z", projects: [], availability: "online", lastHeartbeatAt: "2026-12-07T10:00:00Z",
  capabilities: null, usage: [],
};
const measured: RunnerMirrors = {
  measuredAt: "2026-12-07T06:00:00Z",
  mirrors: [
    { repository: "acme/old", bytes: 300 * MB, partial: true },
    { repository: "acme/api", bytes: 100 * MB, partial: false },
  ],
  prune: null,
};
const done: MirrorPrune = {
  id: "p1", status: "done", requestedAt: "2026-12-07T10:00:00Z", completedAt: "2026-12-07T10:00:05Z",
  removed: [{ repository: "acme/old", bytes: 300 * MB, partial: false }], skipped: 1, freedBytes: 300 * MB,
};

function serve(r: Runner, m: RunnerMirrors) {
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/runners/r1", () => json(r)),
    http.get("/api/runners/r1/mirrors", () => json(m)),
  );
}

describe("repository mirrors on the runner page (KIN-168)", () => {
  it("lists each mirror with its size, largest first, names only", async () => {
    serve(runner, measured);
    const { container } = await renderApp("/machines/r1?tab=storage");
    const card = await screen.findByRole("region", { name: "Repository mirrors" });
    const table = await within(card).findByRole("table", { name: /Repository mirrors/ });
    const rows = within(table).getAllByRole("row").slice(1);
    expect(rows.map((r) => within(r).getByRole("rowheader").textContent)).toEqual([
      "acme/old",
      "acme/api",
    ]);
    expect(within(rows[0]!).getByText("at least 300 MB")).toBeInTheDocument();
    expect(within(rows[1]!).getByText("100 MB")).toBeInTheDocument();
    expect(card.textContent).not.toMatch(/\.git|repos\//);
    await expectAccessible(container);
  });

  it("explains how to allow the measurement when the runner never measured", async () => {
    serve(runner, { measuredAt: null, mirrors: [], prune: null });
    await renderApp("/machines/r1?tab=storage");
    const card = await screen.findByRole("region", { name: "Repository mirrors" });
    expect(await within(card).findByText(/ai-runner run --measure-space/)).toBeInTheDocument();
  });

  it("prunes after a confirmation and step-up, then shows what was freed", async () => {
    let state: RunnerMirrors = measured;
    let posts = 0;
    serve(runner, measured);
    server.use(
      http.get("/api/runners/r1/mirrors", () => json(state)),
      http.post("/api/runners/r1/mirrors/prune", () => {
        posts++;
        if (posts === 1) return json({ error: "step_up_required", message: "confirm", scope: "mirrors_prune:r1", methods: ["password"] }, 403);
        state = { ...measured, mirrors: [measured.mirrors[1]!], prune: done };
        return json({ ...done, status: "pending", completedAt: null, removed: [], skipped: 0, freedBytes: 0 }, 202);
      }),
      http.post("/api/auth/step-up", () =>
        json({ status: "granted", scope: "mirrors_prune:r1", method: "password", expiresAt: "2026-12-07T10:05:00Z" }),
      ),
    );
    await renderApp("/machines/r1?tab=storage");
    const user = userEvent.setup();
    const card = await screen.findByRole("region", { name: "Repository mirrors" });
    await user.click(await within(card).findByRole("button", { name: "Prune unused mirrors" }));
    const confirm = await screen.findByRole("alertdialog", { name: "Prune unused mirrors on wsl-box?" });
    await user.click(within(confirm).getByRole("button", { name: "Prune" }));
    const stepUp = await screen.findByRole("alertdialog", { name: "Confirm it’s you" });
    expect(stepUp).toHaveAccessibleDescription(/Delete unused repository mirrors on machine wsl-box/);
    await fill(user, screen.getByLabelText("Your password"), "correct horse battery");
    await user.click(screen.getByRole("button", { name: "Confirm with password" }));
    await waitFor(() => expect(posts).toBe(2));
    expect(await within(card).findByText(/Freed 300 MB: removed 1 mirror/)).toBeInTheDocument();
    expect(within(card).getByText(/1 unused mirror was kept because it is in use/)).toBeInTheDocument();
    await waitFor(() => expect(within(card).queryByText("acme/old", { selector: "td, th" })).not.toBeInTheDocument());
  });

  it("offers the prune only while the runner is online", async () => {
    serve({ ...runner, availability: "unreachable" }, measured);
    await renderApp("/machines/r1?tab=storage");
    const card = await screen.findByRole("region", { name: "Repository mirrors" });
    const button = await within(card).findByRole("button", { name: "Prune unused mirrors" });
    expect(button).toBeDisabled();
    expect(button).toHaveAccessibleDescription(/machine must be online/);
  });
});
