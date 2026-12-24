import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { Runner, RunnerCheck } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, fill, renderApp } from "../../test/render";

// KIN-289: the public IPv4 a runner's AI CLIs may leave from, or the explicit skip.
const runner: Runner = {
  id: "r1", status: "approved", fingerprint: "SHA256:x", publicKey: "k", hostname: "wsl-box", os: "linux", arch: "amd64",
  version: "0.1.0", enrolledAt: "2026-12-01T10:00:00Z", approvedAt: "2026-12-01T10:00:00Z", disabledAt: null, revokedAt: null,
  lastSeenAt: "2026-12-12T10:00:00Z", projects: [], availability: "online", lastHeartbeatAt: "2026-12-12T10:00:00Z",
  capabilities: null, usage: [],
};
const route = { clis: ["claude", "codex"], ipv4: "203.0.113.7", ipv6: "", ipv6Open: false, confirmIpv6: "", code: "", verdict: "egress_ip_not_set" };
const undecided: RunnerCheck = {
  runnerId: "r1", mode: "undecided", decidedAt: null, supported: true, strict: false, expectedIpv4: "", expectedIpv6: "",
  state: "failed", code: "egress_ip_not_set", routes: [route], checkedAt: "2026-12-12T10:00:00Z",
};

/** Serves one runner whose check changes with each PUT the way the server does it. */
function serve(first: RunnerCheck) {
  let check = first;
  const puts: unknown[] = [];
  let granted = false;
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/runners", () => json([runner])),
    http.get("/api/runners/r1", () => json(runner)),
    http.get("/api/network/runner-checks", () => json([check])),
    http.put("/api/network/runner-checks/r1", async ({ request }) => {
      const body = (await request.json()) as { mode: RunnerCheck["mode"]; ipv4?: string };
      puts.push(body);
      if (body.mode === "skip" && !granted)
        return json({ error: "step_up_required", message: "confirm", scope: "egress_skip:r1", methods: ["password"] }, 403);
      check = { ...check, mode: body.mode, expectedIpv4: body.ipv4 ?? "", state: "passed", code: "" };
      return json(check);
    }),
    http.post("/api/auth/step-up", () => {
      granted = true;
      return json({ status: "granted", scope: "egress_skip:r1", method: "password", expiresAt: "2026-12-12T10:05:00Z" });
    }),
  );
  return puts;
}
const card = () => screen.findByRole("region", { name: "Public IPv4 for AI programs" });

describe("public IPv4 check of a runner (KIN-289)", () => {
  it("offers the check as optional while it is off (KIN-571)", async () => {
    serve(undecided);
    const { container } = await renderApp("/machines/r1?tab=access");
    const c = await card();
    expect(await within(c).findByText("Off")).toBeInTheDocument();
    expect(within(c).getByText(/Turn it on if the AI programs may go out only from addresses you confirm/)).toBeInTheDocument();
    expect(within(c).getByRole("button", { name: "Turn on for 203.0.113.7" })).toBeEnabled();
    expect(within(c).queryByText(/start on this machine only while/)).not.toBeInTheDocument();
    expect(within(c).queryByRole("checkbox")).not.toBeInTheDocument(); // nothing to skip: the check is off
    expect(within(c).queryByText("Confirmed")).not.toBeInTheDocument();
    await expectAccessible(container);
  });

  it("says that an old agent has to be updated before the check can be turned on", async () => {
    serve({ ...undecided, supported: false, routes: [], checkedAt: null });
    await renderApp("/machines/r1?tab=access");
    const c = await card();
    expect(await within(c).findByText(/To turn the check on, update it/)).toBeInTheDocument();
    expect(within(c).queryByRole("button", { name: /Turn on|Check now/ })).not.toBeInTheDocument();
  });

  it("turns the check on for the current address, with the IPv6 the machine uses", async () => {
    const puts = serve({ ...undecided, routes: [{ ...route, ipv6: "2001:db8:1:2::9", confirmIpv6: "2001:db8:1:2::/64" }] });
    const { container } = await renderApp("/machines/r1?tab=access");
    const c = await card();
    expect(await within(c).findByText(/also confirms IPv6 2001:db8:1:2::\/64/)).toBeInTheDocument();
    await expectAccessible(container);
    await userEvent.click(within(c).getByRole("button", { name: "Turn on for 203.0.113.7" }));
    expect(await within(c).findByText("AI programs go out from a confirmed address.")).toBeInTheDocument();
    expect(puts).toEqual([{ mode: "check", ipv4: "203.0.113.7", ipv6: "2001:db8:1:2::/64" }]);
  });

  it("skips the check only after a confirmation and step-up", async () => {
    const puts = serve({ ...undecided, mode: "check", expectedIpv4: "198.51.100.1", code: "egress_ip_mismatch" });
    await renderApp("/machines/r1?tab=access");
    const user = userEvent.setup();
    const box = await within(await card()).findByRole("checkbox", { name: "Skip the IPv4 check on this machine" });
    await user.click(box);
    expect(puts).toEqual([]);
    await user.click(within(await screen.findByRole("alertdialog", { name: "Skip the IPv4 check on wsl-box?" })).getByRole("button", { name: "Skip the check" }));
    const stepUp = await screen.findByRole("alertdialog", { name: "Confirm it’s you" });
    expect(stepUp).toHaveAccessibleDescription(/Skipping the public address check/);
    await fill(user, screen.getByLabelText("Your password"), "correct horse battery");
    await user.click(screen.getByRole("button", { name: "Confirm with password" }));
    expect(await within(await card()).findByText("AI programs start from any address.")).toBeInTheDocument();
    expect(box).toBeChecked();
    expect(puts).toHaveLength(2);
  });

  it("says why AI is paused, with the confirmed and the current address", async () => {
    serve({ ...undecided, mode: "check", expectedIpv4: "198.51.100.1", code: "egress_ip_mismatch", routes: [{ ...route, verdict: "egress_ip_mismatch" }] });
    await renderApp("/machines/r1?tab=access");
    const c = await card();
    expect(await within(c).findByText(/current address is not a confirmed one/)).toBeInTheDocument();
    expect(within(c).getByText("198.51.100.1")).toBeInTheDocument();
    expect(within(c).getByText("203.0.113.7")).toBeInTheDocument();
  });

  it("offers only the skip to an agent that cannot check", async () => {
    serve({ ...undecided, mode: "legacy", supported: false, routes: [], checkedAt: null });
    await renderApp("/machines/r1?tab=access");
    const c = await card();
    expect(await within(c).findByText(/program on this machine is too old/)).toBeInTheDocument();
    expect(within(c).queryByRole("button", { name: /Confirm|Check now/ })).not.toBeInTheDocument();
  });

  it("does not nag about an old agent once the check is skipped", async () => {
    serve({ ...undecided, mode: "skip", supported: false, routes: [], checkedAt: null });
    await renderApp("/machines/r1?tab=access");
    const c = await card();
    expect(await within(c).findByText("AI programs start from any address.")).toBeInTheDocument();
    expect(within(c).queryByText(/program on this machine is too old/)).not.toBeInTheDocument();
  });

  it("asks on the Network page to choose for a runner from before the check (RU)", async () => {
    serve({ ...undecided, mode: "legacy" });
    await renderApp("/network", "ru");
    const notice = await screen.findByRole("region", { name: "Внешний IPv4 машин" });
    expect(within(notice).getByText(/Работают без проверки, как до обновления/)).toBeInTheDocument();
    expect(within(notice).getByRole("link", { name: "wsl-box" })).toHaveAttribute("href", "/machines/r1?tab=access");
  });

  it("leaves machines without a choice off the Network page's notice and names the failed one (KIN-571)", async () => {
    serve(undecided);
    server.use(
      http.get("/api/runners", () => json([runner, { ...runner, id: "r2", hostname: "vpn-box" }])),
      http.get("/api/network/runner-checks", () => json([undecided, { ...undecided, runnerId: "r2", mode: "check" }])),
    );
    await renderApp("/network");
    const notice = await screen.findByRole("region", { name: "Public IPv4 of machines" });
    expect(within(notice).getByRole("link", { name: "vpn-box" })).toHaveAttribute("href", "/machines/r2");
    expect(within(notice).queryByRole("link", { name: "wsl-box" })).not.toBeInTheDocument();
  });
});
