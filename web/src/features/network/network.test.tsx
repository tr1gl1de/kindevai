import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";
import type { NetworkAssignment, NetworkProfile, NetworkProfileRequest, NetworkTest, Runner } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";
import { parseAllow } from "./allow";

const profile: NetworkProfile = {
  id: "p1",
  name: "Corp proxy",
  proxy: { scheme: "socks5", host: "proxy.example", port: 1080, username: "alice", url: "socks5://alice@proxy.example:1080" },
  passwordSet: true,
  enforcement: "strict",
  dns: "proxy",
  failClosed: true,
  expectedIpv4: "203.0.113.7",
  expectedIpv6: "",
  allow: [],
  diagnosticUrl: "",
  assigned: [{ level: "system", target: "" }],
  createdAt: "2026-11-25T10:00:00Z",
  updatedAt: "2026-11-25T10:00:00Z",
};

const runner = { id: "r1", status: "approved", hostname: "wsl-box", projects: [] } as unknown as Runner;

const test1: NetworkTest = {
  id: "t1",
  runnerId: "r1",
  profileId: "",
  status: "failed",
  code: "egress_ip_mismatch",
  detail: "",
  expectedIpv4: "203.0.113.7",
  expectedIpv6: "",
  observedIpv4: "198.51.100.1",
  observedIpv6: "",
  checks: [{ name: "github", host: "github.com", ok: true, code: "", latencyMs: 80 }],
  durationMs: 900,
  requestedAt: "2026-11-25T10:00:00Z",
  completedAt: "2026-11-25T10:00:02Z",
};

function setup(opts: { profiles?: NetworkProfile[]; assignments?: NetworkAssignment[]; tests?: NetworkTest[] } = {}) {
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/network/profiles", () => json(opts.profiles ?? [profile])),
    http.get("/api/network/assignments", () => json(opts.assignments ?? [{ level: "system", target: "", profileId: "p1" }])),
    http.get("/api/network/tests", () => json(opts.tests ?? [test1])),
    http.get("/api/runners", () => json([runner])),
    http.get("/api/projects", () => json([])),
  );
}

describe("network page", () => {
  it("lists profiles without passwords, shows the strict lock and recent tests", async () => {
    setup();
    const { container } = await renderApp("/network");
    const list = await screen.findByRole("table", { name: "Profiles" });
    const row = within(list).getByText("Corp proxy").closest("tr")!;
    expect(row).toHaveTextContent("socks5://alice@proxy.example:1080 password saved");
    expect(row).toHaveTextContent("Strict egress");
    expect(row).toHaveTextContent("1 place");
    expect(screen.getByText(/Strict egress is on for the whole installation/)).toBeInTheDocument();
    const tests = screen.getByRole("table", { name: "Recent tests" });
    expect(within(tests).getByText("Failed")).toBeInTheDocument();
    expect(within(tests).getByText("the egress IP is not the expected one")).toBeInTheDocument();
    expect(within(tests).getByText("198.51.100.1")).toBeInTheDocument();
    await userEvent.setup().click(within(tests).getByRole("button", { name: "Checks: wsl-box" }));
    expect(within(tests).getByText(/Reachable — github/)).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("says the proxy, the strict sandbox and the IPv4 check are optional and off by default (KIN-523)", async () => {
    setup({ profiles: [], assignments: [], tests: [] });
    await renderApp("/network");
    expect(await screen.findByText(/Optional, off by default/)).toBeInTheDocument();
    expect(await screen.findByText(/nothing is checked/)).toBeInTheDocument();
    expect(screen.getByText(/Create a profile only if you want a proxy/)).toBeInTheDocument();
  });

  it("says it in Russian too (KIN-523)", async () => {
    setup({ profiles: [], assignments: [], tests: [] });
    await renderApp("/network", "ru");
    expect(await screen.findByText(/Необязательно, по умолчанию выключено/)).toBeInTheDocument();
    expect(await screen.findByText(/ничего не проверяется/)).toBeInTheDocument();
  });

  it("creates a profile from a proxy URL and maps server validation to the field", async () => {
    setup({ profiles: [], assignments: [], tests: [] });
    let body: NetworkProfileRequest | undefined;
    let calls = 0;
    server.use(
      http.post("/api/network/profiles", async ({ request }) => {
        calls++;
        body = (await request.json()) as NetworkProfileRequest;
        if (calls === 1) return HttpResponse.json({ error: "validation", message: "allow_cidr_too_wide", field: "allow" }, { status: 422 });
        return json({ ...profile, name: body.name }, 201);
      }),
    );
    const user = userEvent.setup();
    const { container } = await renderApp("/network");
    expect(await screen.findByText("No network profiles yet")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "New profile" }));
    await user.click(screen.getByRole("button", { name: "Save profile" }));
    expect(screen.getByLabelText("Name")).toHaveFocus();
    await fill(user, screen.getByLabelText("Name"), "Corp");
    await fill(user, screen.getByLabelText("Proxy URL"), "socks5://alice:pw@proxy.example:1080");
    await fill(user, screen.getByLabelText("Proxy password"), "s3cret");
    await user.selectOptions(screen.getByLabelText("Enforcement"), "strict");
    await fill(user, screen.getByLabelText("Allowed destinations"), "0.0.0.0/0 443");
    await user.click(screen.getByRole("button", { name: "Save profile" }));
    expect(await screen.findByText(/The range is too wide/)).toBeInTheDocument();
    await waitFor(() => expect(screen.getByLabelText("Allowed destinations")).toHaveFocus());
    expect(body).toMatchObject({ name: "Corp", password: "s3cret", enforcement: "strict", allow: [{ cidr: "0.0.0.0/0", ports: [443] }] });
    await expectAccessible(container);
    expect(screen.getByLabelText("Allowed destinations").closest("details")).toHaveAttribute("open");
    await user.clear(screen.getByLabelText("Allowed destinations"));
    await user.click(screen.getByRole("button", { name: "Save profile" }));
    await expectStatus("Profile Corp saved.");
  });

  // KIN-279: a place without a rule follows the whole installation and is not listed.
  it("lists only the rules that were set, adds one and removes it", async () => {
    let rules: NetworkAssignment[] = [{ level: "system", target: "", profileId: "p1" }];
    const sent: NetworkAssignment[] = [];
    setup({ tests: [] });
    server.use(
      http.get("/api/network/assignments", () => json(rules)),
      http.put("/api/network/assignments", async ({ request }) => {
        const a = (await request.json()) as NetworkAssignment;
        sent.push(a);
        rules = [...rules.filter((r) => r.level !== a.level), ...(a.profileId ? [a] : [])];
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const user = userEvent.setup();
    const { container } = await renderApp("/network");
    const table = await screen.findByRole("table", { name: "Where profiles apply" });
    expect(within(table).getAllByRole("row").slice(1).map((r) => r.textContent)).toEqual([expect.stringMatching(/^Whole installationCorp proxy/)]);
    expect(within(table).queryByRole("button", { name: /Remove the rule/ })).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Add rule" }));
    const dialog = screen.getByRole("dialog", { name: "New rule" });
    await user.click(within(dialog).getByRole("button", { name: "Apply" }));
    const where = within(dialog).getByRole("combobox", { name: "Where" });
    expect(where).toHaveFocus();
    expect(where).toHaveAttribute("aria-invalid", "true");
    await expectAccessible(dialog);
    await user.selectOptions(where, "Machine wsl-box");
    await user.selectOptions(within(dialog).getByRole("combobox", { name: "Profile" }), "Corp proxy");
    await user.click(within(dialog).getByRole("button", { name: "Apply" }));
    await expectStatus(/Saved; the machines receive/);
    expect(sent).toEqual([{ level: "runner", target: "r1", profileId: "p1" }]);
    expect(await within(table).findByText("Machine wsl-box")).toBeInTheDocument();
    await expectAccessible(container);

    await user.click(within(table).getByRole("button", { name: "Remove the rule: Machine wsl-box" }));
    await user.click(within(screen.getByRole("alertdialog", { name: "Remove the rule: Machine wsl-box?" })).getByRole("button", { name: "Remove" }));
    await waitFor(() => expect(within(table).queryByText("Machine wsl-box")).not.toBeInTheDocument());
    expect(sent[1]).toEqual({ level: "runner", target: "r1", profileId: "" });
  });

  it("takes the profile off the whole installation, and names a rule of a machine that is gone", async () => {
    setup({ tests: [], assignments: [{ level: "system", target: "", profileId: "p1" }, { level: "runner", target: "old", profileId: "p1" }] });
    let assigned: NetworkAssignment | undefined;
    server.use(
      http.put("/api/network/assignments", async ({ request }) => {
        assigned = (await request.json()) as NetworkAssignment;
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const user = userEvent.setup();
    await renderApp("/network");
    expect(await screen.findByRole("button", { name: "Remove the rule: Machine old" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Edit the profile: Whole installation" }));
    const dialog = screen.getByRole("dialog", { name: "Profile for: Whole installation" });
    await user.selectOptions(within(dialog).getByRole("combobox", { name: "Profile" }), "None (direct)");
    await user.click(within(dialog).getByRole("button", { name: "Apply" }));
    await waitFor(() => expect(assigned).toEqual({ level: "system", target: "", profileId: "" }));
  });

  it("says which settings agents do not follow outside Strict egress, and keeps their values", async () => {
    const monitor: NetworkProfile = { ...profile, enforcement: "monitor", dns: "system", failClosed: true, allow: [{ host: "api.example.com", ports: [443] }] };
    setup({ profiles: [monitor], tests: [] });
    let body: NetworkProfileRequest | undefined;
    server.use(
      http.put("/api/network/profiles/p1", async ({ request }) => {
        body = (await request.json()) as NetworkProfileRequest;
        return json(monitor);
      }),
    );
    const user = userEvent.setup();
    await renderApp("/network");
    await user.click(await screen.findByRole("button", { name: "Edit profile Corp proxy" }));
    const dialog = screen.getByRole("dialog", { name: "Edit profile Corp proxy" });
    expect(within(dialog).getByRole("combobox", { name: "Enforcement" })).toHaveAccessibleDescription(/Works like Off/);
    expect(within(dialog).getByText(/agents do not follow them/)).toBeInTheDocument();
    expect(within(dialog).getByLabelText("Proxy password")).toHaveValue("");
    await fill(user, within(dialog).getByLabelText("Name"), " 2");
    await user.click(within(dialog).getByRole("button", { name: "Save profile" }));
    await waitFor(() => expect(body).toMatchObject({ name: "Corp proxy 2", dns: "system", failClosed: true, allow: [{ host: "api.example.com", ports: [443] }] }));
    expect(body).not.toHaveProperty("password");
  });

  it("runs the network test on a machine", async () => {
    setup({ assignments: [], tests: [] });
    let requested: unknown;
    server.use(
      http.post("/api/network/tests", async ({ request }) => {
        requested = await request.json();
        return json({ ...test1, status: "pending", code: "" }, 202);
      }),
    );
    const user = userEvent.setup();
    await renderApp("/network");
    await user.click(await screen.findByRole("button", { name: "Test the network" }));
    await waitFor(() => expect(requested).toEqual({ runnerId: "r1", profileId: "" }));
  });

  it("asks before deleting and explains a profile in use, in Russian", async () => {
    setup();
    server.use(http.delete("/api/network/profiles/p1", () => apiError(409, "in_use", "assigned")));
    const user = userEvent.setup();
    await renderApp("/network", "ru");
    await user.click(await screen.findByRole("button", { name: "Удалить профиль Corp proxy" }));
    const dialog = screen.getByRole("alertdialog", { name: "Удалить профиль Corp proxy?" });
    await user.click(within(dialog).getByRole("button", { name: "Удалить" }));
    expect(await screen.findByText("Профиль используется. Сначала уберите его в разделе «Где применяются профили».")).toBeInTheDocument();
  });
});

describe("parseAllow", () => {
  it("parses hosts and CIDRs with ports and rejects malformed lines", () => {
    expect(parseAllow("*.github.com 443,22\n\n203.0.113.0/24 8443")).toEqual([
      { host: "*.github.com", ports: [443, 22] },
      { cidr: "203.0.113.0/24", ports: [8443] },
    ]);
    expect(parseAllow("api.example.com")).toBeUndefined();
    expect(parseAllow("api.example.com 0")).toBeUndefined();
    expect(parseAllow("a b c")).toBeUndefined();
  });
});
