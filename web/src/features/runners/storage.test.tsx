import { screen, within } from "@testing-library/react";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { Me, Runner } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";

const signedIn = (me: Me = owner) => server.use(http.get("/api/auth/me", () => json(me)));

describe("runner liveness and capabilities", () => {
  it("shows availability, last heartbeat and the reported CLIs", async () => {
    const r: Runner = {
      id: "r1", status: "approved", fingerprint: "SHA256:x", publicKey: "k", hostname: "wsl-box", os: "linux", arch: "amd64",
      version: "0.1.0", enrolledAt: "2026-11-24T10:00:00Z", approvedAt: "2026-11-24T10:00:00Z", disabledAt: null, revokedAt: null,
      lastSeenAt: "2026-11-24T12:00:00Z", projects: [], availability: "unreachable", lastHeartbeatAt: "2026-11-24T12:00:00Z",
      capabilities: { os: "linux", arch: "amd64", wsl: true, strictEgress: false, reportedAt: "2026-11-24T11:00:00Z",
        tools: [{ name: "claude", version: "1.0.3 (Claude Code)" }, { name: "git", version: "git version 2.43.0" }] },
    };
    signedIn();
    server.use(http.get("/api/runners/r1", () => json(r)), http.get("/api/projects", () => json([])));
    const { container } = await renderApp("/runners/r1");
    expect(await screen.findByRole("heading", { level: 1, name: "wsl-box" })).toBeInTheDocument();
    expect(screen.getByText("Unreachable")).toBeInTheDocument();
    expect(screen.getByText(/missed 3 heartbeats/)).toBeInTheDocument();
    const caps = screen.getByRole("region", { name: "Capabilities" });
    expect(within(caps).getByText("1.0.3 (Claude Code)")).toBeInTheDocument();
    expect(within(caps).getByText("codex")).toBeInTheDocument();
    expect(within(caps).getAllByText("Not found").length).toBeGreaterThan(0);
    expect(within(caps).getByText("Yes")).toBeInTheDocument(); // WSL2
    await expectAccessible(container);
  });
});
