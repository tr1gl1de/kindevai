import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, describe, expect, it, onTestFinished } from "vitest";
import type { Me, Project, Runner, RunnerCheck, SetupGuide, TaskState } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, renderApp } from "../../test/render";
import { stubViewport } from "../../test/viewport";

const at = "2026-12-01T10:00:00Z";
const project: Project = { id: "p1", slug: "shop", name: "Shop", myRole: "owner", createdAt: at };
const signIn = { exact: true, options: [{ method: "setup_token", commands: ["claude setup-token"] }] };
const cli = (login: string) => ({ name: "claude", installed: true, version: "2.1.0 (Claude Code)", login, signIn });

const runner = (over: Partial<Runner> = {}): Runner => ({
  id: "m1", status: "approved", availability: "online", fingerprint: "SHA256:abc", publicKey: "k", hostname: "build-box", os: "linux", arch: "amd64",
  version: "0.1.0", enrolledAt: at, approvedAt: at, disabledAt: null, revokedAt: null, lastSeenAt: at, projects: [{ id: "p1", name: "Shop" }],
  lastHeartbeatAt: at, capabilities: null, clis: [cli("signed_in")] as Runner["clis"], ...over,
});
const check = (mode: RunnerCheck["mode"]) =>
  ({ runnerId: "m1", mode, state: "unknown", supported: true, code: "", expectedIpv4: "", expectedIpv6: "", checkedAt: null,
    routes: [{ clis: ["claude"], ipv4: "203.0.113.7", ipv6: "", ipv6Open: false, confirmIpv6: "" }] });

const githubApp = {
  appId: 42, slug: "kindevai-x", privateKey: { set: true, updatedAt: null }, webhookSecret: { set: true, updatedAt: null }, updatedAt: at,
  check: { status: "ok", detail: "kindevai-x", requestedAt: null, checkedAt: at }, lastDeliveryAt: null,
  installations: [{ account: "acme", url: "https://github.com/settings/installations/7", suspended: false, missing: [], runners: true }],
};
const repository = { projectId: "p1", fullName: "acme/online-shop", integrationBranch: "dev", ready: true };
const guideOf = (over: Partial<SetupGuide> = {}): SetupGuide => ({
  dismissed: false, dismissedAt: null, hasRepository: !!over.repository, repository: null, hasPullRequest: false, sampleTaskId: "", usesYouTrack: false, publicUrl: "", ...over,
});
const repo = (github: object = {}) => ({
  id: "r1", owner: "acme", name: "online-shop", fullName: "acme/online-shop", integrationBranch: "dev", protectedBranches: ["main", "master"], createdAt: at, updatedAt: at,
  github: { installed: true, defaultBranch: "main", protection: "protected", unprotected: [], branchMissing: false, sync: { status: "ok", requestedAt: null, checkedAt: at }, ...github },
});

/** What the fake panel has; a test changes it as a person or a machine would. */
function panel(start: { guide?: Partial<SetupGuide>; github?: unknown; youtrack?: unknown; projects?: Project[]; runners?: Runner[]; checks?: object[]; repo?: object; me?: Me } = {}) {
  const state = {
    guide: guideOf(start.guide), github: start.github ?? null, youtrack: start.youtrack ?? null, projects: start.projects ?? [], runners: start.runners ?? [], checks: start.checks ?? [], repo: start.repo ?? repo(),
  };
  server.use(
    http.get("/api/auth/me", () => json(start.me ?? owner)),
    http.get("/api/setup/guide", () => json(state.guide)),
    http.get("/api/projects", () => json(state.projects)),
    http.get("/api/runners", () => json(state.runners)),
    http.get("/api/runners/m1", () => json(state.runners[0])),
    http.get("/api/network/runner-checks", () => json(state.checks)),
    http.get("/api/integrations", () => json({ youtrack: state.youtrack, github: state.github })),
    http.get("/api/github/repositories", () => json({ repositories: [{ id: 1, fullName: "acme/online-shop", private: true, archived: false, syncedAt: at }, { id: 2, fullName: "acme/old", private: true, archived: true, syncedAt: at }] })),
    http.get("/api/projects/:id/integrations", ({ params }) => json({ projectId: params.id, youtrackProject: "", repositories: state.guide.repository ? [state.repo] : [] })),
  );
  return state;
}
const connected = { github: githubApp, projects: [project], guide: { repository } };
const ready = { ...connected, runners: [runner()], checks: [check("skip")] };

const row = (name: RegExp | string) => screen.getByRole("heading", { level: 2, name }).closest("li")!;
const toggle = (name: RegExp | string) => screen.getByRole("button", { name });

describe("the guide to the first task (KIN-282)", () => {
  it("shows six steps from the real state and opens only the first one left", async () => {
    panel({ github: githubApp });
    const { container } = await renderApp("/setup");
    expect(await screen.findByRole("heading", { level: 1, name: "Let's run your first task" })).toBeInTheDocument();
    expect(screen.getByText("2 of 6 steps done")).toBeInTheDocument();
    expect(within(screen.getByRole("main")).getAllByRole("heading", { level: 2 }).slice(0, 6).map((h) => h.textContent)).toEqual([
      "Owner account createdDone", "GitHub connectedDone", "Choose a repositoryTo do", "Add a machineTo do", "Sign in to Claude Code or CodexTo do", "Run the first taskTo do",
    ]);
    expect(toggle(/Choose a repository/)).toHaveAttribute("aria-expanded", "true");
    expect(toggle(/Add a machine/)).toHaveAttribute("aria-expanded", "false");
    expect(within(row(/GitHub connected/)).getByText("acme")).toBeInTheDocument();
    // Telegram, YouTrack and people are not steps.
    expect(screen.queryByRole("button", { name: /to a YouTrack project/ })).not.toBeInTheDocument();
    const later = screen.getByRole("region", { name: "Not needed right now" });
    expect(within(later).getAllByRole("link").map((a) => a.getAttribute("href"))).toEqual(["/settings/telegram", "/integrations", "/users"]);
    expect(await screen.findByLabelText("Repository")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("starts with GitHub in one click, with the way by hand and what to do when it does not work", async () => {
    panel();
    await renderApp("/setup");
    expect(await screen.findByRole("button", { name: "Connect GitHub" })).toBeInTheDocument();
    expect(screen.getByText("Connect by hand")).toBeInTheDocument();
    await userEvent.setup().click(screen.getByText("Not working?"));
    expect(screen.getByText(/Invalid GitHub App configuration/)).toBeVisible();
    expect(screen.getByRole("link", { name: "More in the documentation" })).toHaveAttribute("href", expect.stringMatching(/troubleshooting\/#github$/));
  });

  it("KIN-635: says why the list of repositories was not read again, with the form shown", async () => {
    panel({ github: githubApp });
    server.use(http.post("/api/integrations/github/check", () => apiError(500, "internal")));
    await renderApp("/setup");
    await screen.findByLabelText("Repository");
    const user = userEvent.setup();
    await user.click(screen.getByText("Not working?"));
    await user.click(screen.getByRole("button", { name: "Read the list again" }));
    expect(await screen.findByRole("alert")).toBeInTheDocument();
  });

  it("creates the project named after the repository chosen from the list", async () => {
    const state = panel({ github: githubApp });
    let made: unknown;
    let added: unknown;
    server.use(
      http.post("/api/projects", async ({ request }) => {
        made = await request.json();
        state.projects = [{ ...project, name: "Online shop" }];
        return json(state.projects[0], 201);
      }),
      http.post("/api/projects/p1/repositories", async ({ request }) => {
        added = await request.json();
        state.guide = guideOf({ repository });
        return json(repo(), 201);
      }),
    );
    await renderApp("/setup");
    const user = userEvent.setup();
    const list = await screen.findByLabelText("Repository");
    expect(within(list).queryByRole("option", { name: "acme/old" })).not.toBeInTheDocument(); // archived
    await user.click(screen.getByRole("button", { name: "Use this repository" }));
    expect(list).toHaveAccessibleDescription(/Choose a repository from the list/);
    await user.selectOptions(list, "acme/online-shop");
    expect(screen.getByLabelText("Project name")).toHaveValue("Online shop");
    expect(screen.getByLabelText("Branch for the agents' work")).toHaveValue("dev");
    await user.click(screen.getByRole("button", { name: "Use this repository" }));
    expect(await screen.findByText("Done! This step is complete.")).toBeInTheDocument();
    expect(made).toEqual({ name: "Online shop", slug: "online-shop" });
    expect(added).toEqual({ owner: "acme", name: "online-shop", integrationBranch: "dev" });
    expect(within(row(/Repository and project/)).getByText("acme/online-shop → project “Online shop”, branch dev")).toBeInTheDocument();
    // On to the next step, with the focus.
    await user.click(screen.getByRole("button", { name: "Continue" }));
    await waitFor(() => expect(toggle(/Add a machine/)).toHaveFocus());
    expect(toggle(/Add a machine/)).toHaveAttribute("aria-expanded", "true");
  });

  it("keeps the project it made when the repository is refused, and does not make another", async () => {
    const state = panel({ github: githubApp });
    let made = 0;
    server.use(
      http.post("/api/projects", () => {
        made++;
        state.projects = [project];
        return json(project, 201);
      }),
      http.post("/api/projects/p1/repositories", () => apiError(409, "repository_exists")),
    );
    await renderApp("/setup");
    const user = userEvent.setup();
    await user.selectOptions(await screen.findByLabelText("Repository"), "acme/online-shop");
    await user.click(screen.getByRole("button", { name: "Use this repository" }));
    await waitFor(() => expect(screen.getByLabelText("Repository")).toHaveAttribute("aria-invalid", "true"));
    expect(await screen.findByLabelText("Project")).toHaveValue("p1");
    await user.click(screen.getByRole("button", { name: "Use this repository" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Use this repository" })).toBeEnabled());
    expect(made).toBe(1);
  });

  it("says that the GitHub plan has no branch rules instead of how to add one (KIN-319)", async () => {
    panel({ ...connected, guide: { repository }, repo: repo({ protection: "unprotected", unprotected: ["main"], noBranchRules: true }) });
    await renderApp("/setup");
    await screen.findByText("3 of 6 steps done");
    await userEvent.setup().click(toggle(/repository/i));
    expect(await screen.findByText(/does not offer branch rules for private repositories on your plan/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "How to protect it" })).not.toBeInTheDocument();
  });

  it("says how to create the missing branch and looks again", async () => {
    const state = panel({ ...connected, guide: { repository: { ...repository, ready: false } }, repo: repo({ branchMissing: true }) });
    server.use(
      http.post("/api/projects/p1/repositories/r1/sync", () => {
        state.repo = repo();
        state.guide = guideOf({ repository });
        return json(state.repo);
      }),
    );
    await renderApp("/setup");
    expect(await screen.findByText(/has no branch “dev” yet/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open the branches on GitHub" })).toHaveAttribute("href", "https://github.com/acme/online-shop/branches");
    await userEvent.setup().click(screen.getByRole("button", { name: "Check again" }));
    expect(await screen.findByText("Done! This step is complete.", undefined, { timeout: 8000 })).toBeInTheDocument();
  });

  it("creates the missing branch with one button, only when it is pressed", async () => {
    const state = panel({ ...connected, guide: { repository: { ...repository, ready: false } }, repo: repo({ branchMissing: true }) });
    const asked: unknown[] = [];
    server.use(
      http.post("/api/projects/p1/repositories/r1/branch", async ({ request }) => {
        asked.push(await request.json());
        state.repo = repo();
        state.guide = guideOf({ repository });
        return json(repo({ branchMissing: true, sync: { status: "pending", requestedAt: at, checkedAt: null } }), 202);
      }),
    );
    await renderApp("/setup");
    const button = await screen.findByRole("button", { name: "Create branch “dev”" });
    expect(screen.getByText(/from “main” as it is now/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open the branches on GitHub" })).toBeInTheDocument(); // the way by hand stays
    expect(asked).toEqual([]);
    await userEvent.setup().click(button);
    expect(await screen.findByText("Done! This step is complete.", undefined, { timeout: 8000 })).toBeInTheDocument();
    expect(asked).toEqual([{ branch: "dev" }]);
  });

  it.each([
    ["empty_repository", /has no commits yet/],
    ["unprocessable", /A rule of the repository may forbid/],
    ["permission_missing", /The branch was not created\. The GitHub App lacks a permission/],
  ])("says why the branch was not created (%s) and leaves both ways open", async (branchError, text) => {
    panel({ ...connected, guide: { repository: { ...repository, ready: false } }, repo: repo({ branchMissing: true, branchError }) });
    await renderApp("/setup");
    expect(await screen.findByRole("alert")).toHaveTextContent(text);
    expect(screen.getByRole("button", { name: "Create branch “dev”" })).toBeEnabled();
    expect(screen.getByRole("link", { name: "Open the branches on GitHub" })).toBeInTheDocument();
  });

  it("asks to look again when the branch is no longer missing", async () => {
    panel({ ...connected, guide: { repository: { ...repository, ready: false } }, repo: repo({ branchMissing: true }) });
    server.use(http.post("/api/projects/p1/repositories/r1/branch", () => json({ error: "branch_changed", message: "x" }, 409)));
    await renderApp("/setup");
    await userEvent.setup().click(await screen.findByRole("button", { name: "Create branch “dev”" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("The repository has changed in the meantime");
    server.use(http.post("/api/projects/p1/repositories/r1/sync", () => json(repo({ branchMissing: true }))));
    await userEvent.setup().click(screen.getByRole("button", { name: "Check again" }));
    await waitFor(() => expect(screen.queryByRole("alert")).not.toBeInTheDocument());
  });

  it("offers the new name of a renamed repository and switches only when asked (KIN-362)", async () => {
    const renamed = { ...repo({ installed: false, sync: { status: "failed", code: "renamed", detail: "acme/shop", requestedAt: null, checkedAt: at } }), testCommand: "make test", role: "backend", main: true };
    const state = panel({ ...connected, guide: { repository: { ...repository, ready: false } }, repo: renamed });
    const asked: unknown[] = [];
    const note = async (request: Request) => asked.push([request.method, new URL(request.url).pathname, request.method === "DELETE" ? null : await request.json()]);
    server.use(
      http.post("/api/projects/p1/repositories", async ({ request }) => {
        await note(request);
        return json({ ...repo(), id: "r2", name: "shop", fullName: "acme/shop" }, 201);
      }),
      http.put("/api/projects/p1/repositories/r2", async ({ request }) => {
        await note(request);
        return json(repo());
      }),
      http.delete("/api/projects/p1/repositories/r1", async ({ request }) => {
        await note(request);
        state.repo = { ...repo(), id: "r2", name: "shop", fullName: "acme/shop" };
        state.guide = guideOf({ repository: { ...repository, fullName: "acme/shop" } });
        return new Response(null, { status: 204 });
      }),
    );
    const { container } = await renderApp("/setup");
    expect(await screen.findByText(/this repository is now called acme\/shop/)).toBeInTheDocument();
    expect(screen.queryByText(/later/i, { selector: ".warning" })).not.toBeInTheDocument();
    await expectAccessible(container);
    expect(asked).toEqual([]);
    await userEvent.setup().click(screen.getByRole("button", { name: "Connect under the new name: acme/shop" }));
    expect(await screen.findByText("Done! This step is complete.", undefined, { timeout: 8000 })).toBeInTheDocument();
    expect(asked).toEqual([
      ["POST", "/api/projects/p1/repositories", { owner: "acme", name: "shop", integrationBranch: "dev" }],
      ["PUT", "/api/projects/p1/repositories/r2", { integrationBranch: "dev", testCommand: "make test", role: "backend", main: true }],
      ["DELETE", "/api/projects/p1/repositories/r1", null],
    ]);
  });

  it("goes on where a switch to the new name was cut short, and loses no settings (KIN-362)", async () => {
    const old = { ...repo({ sync: { status: "failed", code: "renamed", detail: "acme/shop", requestedAt: null, checkedAt: at } }), testCommand: "make test", role: "backend" };
    const added = { ...repo(), id: "r2", name: "shop", fullName: "acme/shop" };
    panel({ ...connected, guide: { repository: { ...repository, ready: false } }, repo: old });
    let here: object[] = [old];
    const asked: string[] = [];
    let settings: unknown;
    server.use(
      http.get("/api/projects/p1/integrations", () => json({ projectId: "p1", youtrackProject: "", repositories: here })),
      http.post("/api/projects/p1/repositories", () => {
        asked.push("POST");
        here = [old, added];
        return json(added, 201);
      }),
      http.put("/api/projects/p1/repositories/r2", async ({ request }) => {
        asked.push("PUT");
        if (asked.length < 3) return apiError(500, "internal");
        settings = await request.json();
        return json(added);
      }),
      http.delete("/api/projects/p1/repositories/r1", () => {
        asked.push("DELETE");
        return new Response(null, { status: 204 });
      }),
    );
    await renderApp("/setup");
    const user = userEvent.setup();
    const button = await screen.findByRole("button", { name: /Connect under the new name/ });
    await user.click(button);
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(asked).toEqual(["POST", "PUT"]); // the old entry, which has the settings, stays
    await user.click(screen.getByRole("button", { name: /Connect under the new name/ }));
    await waitFor(() => expect(asked).toEqual(["POST", "PUT", "PUT", "DELETE"]));
    expect(settings).toEqual({ integrationBranch: "dev", testCommand: "make test", role: "backend" });
  });

  it("keeps the old entry when the new name is taken, and says what to do when the App cannot see it (KIN-362)", async () => {
    const failed = (detail: string | null) => repo({ sync: { status: "failed", code: "renamed", detail, requestedAt: null, checkedAt: at } });
    const state = panel({ ...connected, guide: { repository: { ...repository, ready: false } }, repo: failed("acme/shop") });
    server.use(
      http.post("/api/projects/p1/repositories", () => apiError(409, "repository_exists")),
      http.post("/api/projects/p1/repositories/r1/sync", () => {
        state.repo = failed(null);
        return json(state.repo);
      }),
    );
    await renderApp("/setup");
    await userEvent.setup().click(await screen.findByRole("button", { name: /Connect under the new name/ }));
    expect(await screen.findByRole("alert")).toHaveTextContent("acme/shop is already connected in another project");
    await userEvent.setup().click(screen.getByRole("button", { name: "Check again" }));
    expect(await screen.findByText(/Add it to the App's installation on GitHub/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Connect under the new name/ })).not.toBeInTheDocument();
  });

  it("leads a machine from the command to ready: approval, then the CLI, with no IPv4 step (KIN-571)", async () => {
    const state = panel(connected);
    let approved: unknown;
    server.use(
      http.post("/api/runners/enrollment-tokens", () => {
        setTimeout(() => (state.runners = [runner({ status: "pending", availability: "never_connected", projects: [], clis: [] })]), 0);
        return json({ enrollmentToken: { id: "t1", state: "pending", createdAt: at, expiresAt: "2026-12-07T11:00:00Z" }, token: "secret-token", install: { server: "", version: "", ciWorkloads: false } }, 201);
      }),
      http.post("/api/runners/:id/approve", async ({ request }) => {
        approved = await request.json();
        state.runners = [runner({ clis: [cli("signed_out")] as Runner["clis"] })];
        state.checks = [check("undecided")];
        return json(state.runners[0]);
      }),
    );
    await renderApp("/setup");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Show the command" }));
    expect(await screen.findByText("secret-token")).toBeInTheDocument();
    expect(screen.getByText(/install\.sh \| sh -s -- runner --server http:\/\/localhost/).textContent).not.toContain("secret-token");
    expect(screen.getByText("Waiting for the machine… This page notices it by itself.")).toBeInTheDocument();
    // The token is shown once: a look at another step does not lose it.
    await user.click(toggle(/Sign in to Claude Code/));
    expect(screen.queryByText("secret-token")).not.toBeInTheDocument();
    await user.click(toggle(/^Add a machine/));
    expect(screen.getByText("secret-token")).toBeInTheDocument();

    expect(await screen.findByText("build-box has connected and waits for your approval.", undefined, { timeout: 8000 })).toBeInTheDocument();
    expect(screen.getByText("SHA256:abc")).toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "Shop" })).toBeChecked(); // the guide's project
    await user.click(screen.getByRole("button", { name: "Approve machine" }));

    expect(await screen.findByText("Done! This step is complete.", undefined, { timeout: 8000 })).toBeInTheDocument();
    expect(approved).toEqual({ projectIds: ["p1"] });
    expect(screen.queryByText("secret-token")).not.toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Public IPv4 for AI programs" })).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Continue" }));
    const clis = await screen.findByRole("region", { name: "AI programs" });
    expect(within(clis).getByText("claude setup-token")).toBeInTheDocument();
    state.runners = [runner()];
    await waitFor(() => expect(toggle(/AI program signed in/)).toBeInTheDocument(), { timeout: 8000 });
    expect(within(row(/AI program signed in/)).getByText("Claude Code", { selector: ".setup-fact" })).toBeInTheDocument();
  });

  it("shows the address card for a machine whose IPv4 check does not pass", async () => {
    panel({ ...connected, runners: [runner()], checks: [{ ...check("check"), state: "failed", code: "egress_ip_mismatch", expectedIpv4: "198.51.100.1" }] });
    await renderApp("/setup?step=machine");
    expect(await screen.findByText(/The IPv4 check you turned on for this machine does not pass yet/)).toBeInTheDocument();
    expect(await screen.findByRole("region", { name: "Public IPv4 for AI programs" })).toBeInTheDocument();
  });

  it("says that it waits for the address, not that AI is paused, while a check that is on has no result", async () => {
    panel({ ...connected, runners: [runner()], checks: [check("check")] });
    await renderApp("/setup?step=machine");
    expect(await screen.findByText("The IPv4 check is on. Waiting for this machine to report its address.")).toBeInTheDocument();
    expect(screen.queryByText(/does not pass yet/)).not.toBeInTheDocument();
  });

  it("shows no address card for a machine just approved, whose check is not loaded yet", async () => {
    panel({ ...connected, runners: [runner()], checks: [] });
    await renderApp("/setup?step=machine");
    expect(await screen.findByText("Checking the machine…")).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Public IPv4 for AI programs" })).not.toBeInTheDocument();
    expect(screen.queryByText(/IPv4/)).not.toBeInTheDocument();
  });

  it("keeps the one-time token on screen when a background poll fails", async () => {
    panel(connected);
    let polls = 0;
    server.use(
      http.get("/api/runners", () => (++polls > 1 ? apiError(502, "bad_gateway") : json([]))),
      http.post("/api/runners/enrollment-tokens", () =>
        json({ enrollmentToken: { id: "t1", state: "pending", createdAt: at, expiresAt: "2026-12-07T11:00:00Z" }, token: "secret-token", install: { server: "", version: "", ciWorkloads: false } }, 201),
      ),
    );
    await renderApp("/setup");
    await userEvent.setup().click(await screen.findByRole("button", { name: "Show the command" }));
    expect(await screen.findByText("secret-token")).toBeInTheDocument();
    await waitFor(() => expect(polls).toBeGreaterThan(1), { timeout: 8000 });
    expect(screen.getByText("secret-token")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Try again" })).not.toBeInTheDocument();
  });

  it("offers another machine while the known one is away", async () => {
    panel({ ...ready, runners: [runner({ availability: "unreachable" })] });
    await renderApp("/setup");
    expect(await screen.findByRole("link", { name: "Open build-box" })).toHaveAttribute("href", "/machines/m1");
    expect(screen.getByRole("link", { name: "Connect another machine instead" })).toHaveAttribute("href", "/machines");
  });

  it("gives the project to a machine that works for another one", async () => {
    const state = panel({ ...ready, runners: [runner({ projects: [{ id: "p2", name: "Docs" }] })] });
    let saved: unknown;
    server.use(
      http.put("/api/runners/m1/projects", async ({ request }) => {
        saved = await request.json();
        state.runners = [runner()];
        return json(state.runners[0]);
      }),
    );
    await renderApp("/setup");
    expect(await screen.findByText(/does not work for this project yet/)).toBeInTheDocument();
    await userEvent.setup().click(await screen.findByRole("button", { name: "Save projects" }));
    await waitFor(() => expect(saved).toEqual({ projectIds: ["p2", "p1"] }));
    expect(await screen.findByText("Done! This step is complete.")).toBeInTheDocument();
  });

  it("does not hold up a machine whose agent says nothing about its CLIs", async () => {
    panel({ ...ready, runners: [runner({ clis: undefined })] });
    await renderApp("/setup");
    expect(await screen.findByText(/does not say which AI programs it has/)).toBeInTheDocument();
    await userEvent.setup().click(screen.getByRole("button", { name: "Do this later" }));
    expect(await screen.findByRole("button", { name: "Start the example task" })).toBeEnabled();
  });

  it.each([["en", "Start the example task"], ["ru", "Запустить пример"]] as const)("starts the sample task and opens its page: %s", async (lang, name) => {
    panel(ready);
    let body: unknown;
    server.use(
      http.post("/api/setup/sample-task", async ({ request }) => {
        body = await request.json();
        return json({ taskId: "t9" });
      }),
      http.get("/api/tasks/t9", () => apiError(404, "not_found")),
    );
    const { container } = await renderApp("/setup", lang);
    const start = await screen.findByRole("button", { name });
    expect(screen.getByText(lang === "en" ? /nothing is merged without your decision/ : /без вашего решения ничего не сливается/)).toBeInTheDocument();
    await expectAccessible(container);
    await userEvent.setup().click(start);
    await waitFor(() => expect(body).toEqual({ language: lang }));
    await waitFor(() => expect(screen.queryByRole("button", { name })).not.toBeInTheDocument()); // the task's page
  });

  it("offers to link the project once YouTrack is connected, without making it a step (KIN-322)", async () => {
    panel({ ...connected, youtrack: { baseUrl: "https://acme.youtrack.cloud", token: { set: true, updatedAt: at }, updatedAt: at, check: { status: "ok", requestedAt: null, checkedAt: at } } });
    await renderApp("/setup");
    const later = await screen.findByRole("region", { name: "Not needed right now" });
    expect(await within(later).findByRole("link", { name: /^Link .* to a YouTrack project$/ })).toHaveAttribute("href", expect.stringMatching(/^\/projects\/[^/]+\/tracker#youtrack$/));
    expect(within(later).getByText(/Run the sample task first/)).toBeInTheDocument();
    expect(screen.getByText("3 of 6 steps done")).toBeInTheDocument();
  });

  it.each([["sample_tracker", /takes its tasks from YouTrack/], ["planner_unavailable", /planner is not available/]])("says why the sample cannot start: %s", async (code, text) => {
    panel(ready);
    server.use(http.post("/api/setup/sample-task", () => apiError(409, code)));
    await renderApp("/setup");
    await userEvent.setup().click(await screen.findByRole("button", { name: "Start the example task" }));
    expect(await screen.findByText(text)).toBeInTheDocument();
  });

  const task = (state: TaskState, pullRequests: object[] = []) => ({
    task: { id: "t9", projectId: "p1", title: "Add a short project overview to the README", state, planRevision: 1, createdAt: at, updatedAt: at },
    revision: null, planning: null, execution: null, canManage: true, time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false }, pullRequests,
  });

  it("shows where the sample task is and what it wants", async () => {
    panel({ ...ready, guide: { repository, sampleTaskId: "t9" } });
    server.use(
      http.get("/api/tasks/t9", () => json(task("AWAITING_APPROVAL"))),
      http.get("/api/approvals", () => json([{ id: "a2", taskId: "t9", state: "pending", scope: "integrate_dev" }, { id: "a1", taskId: "t9", state: "pending", scope: "execute" }])),
    );
    await renderApp("/setup");
    expect(await screen.findByText("The plan is ready and waits for your decision.")).toBeInTheDocument();
    expect(await screen.findByRole("link", { name: "Read the plan" })).toHaveAttribute("href", "/approvals/a1");
    expect(screen.queryByRole("button", { name: "Start the example task" })).not.toBeInTheDocument();
  });

  // KIN-590: the reason "runner" alone sounds like it ends by itself; a machine that is off waits for a person.
  it.each([["runner", "runner_offline"], ["cli_limit", "cli_auth"]])("says a stopped sample task waits for the Owner when only they can lift it: %s, %s", async (blockReason, kind) => {
    panel({ ...ready, guide: { repository, sampleTaskId: "t9" } });
    const stopped = task("BLOCKED");
    server.use(
      http.get("/api/tasks/t9", () => json({ ...stopped, task: { ...stopped.task, blockReason } })),
      http.get("/api/blockers", ({ request }) => new URL(request.url).searchParams.get("taskId") !== "t9" ? apiError(500, "internal") : json({
        generatedAt: at, truncated: false, summary: { total: 1, mine: 1, byKind: {}, byWho: {} },
        blockers: [{ id: "b1", kind, projectId: "p1", projectName: "Web", taskId: "t9", taskState: "BLOCKED", title: "x", who: { kind: "owner" }, action: "open_runner", where: { href: "/tasks/t9" }, impact: 1, actionable: true, since: at }],
      })),
    );
    await renderApp("/setup");
    const line = (await screen.findByText("The task is waiting. Open it to see what for.")).closest("output")!;
    expect(await within(line as HTMLElement).findByText("Waiting for you")).toBeInTheDocument();
    expect(line).not.toHaveTextContent("In progress");
  });

  // KIN-608: the task page read the empty list just before the plan was ready, and the guide kept that answer.
  it.each([["en", "Read the plan"], ["ru", "Прочитать план"]] as const)("leads to the plan that was ready after the task page was read: %s", async (lang, name) => {
    onTestFinished(stubViewport(1280));
    panel({ ...ready, guide: { repository, sampleTaskId: "t9" } });
    let state: TaskState = "ANALYZING";
    let reads = 0;
    server.use(
      http.get("/api/tasks/t9", () => json(task(state))),
      http.get("/api/approvals", ({ request }) => {
        if (new URL(request.url).searchParams.get("taskId") === "t9") reads++;
        return json(state === "ANALYZING" ? [] : [{ id: "a1", taskId: "t9", state: "pending", scope: "execute" }]);
      }),
    );
    await renderApp("/tasks/t9", lang, null, { retry: false, staleTime: 30_000 }); // as main.tsx
    await waitFor(() => expect(reads).toBeGreaterThan(0), { timeout: 15_000 });
    await userEvent.setup().click(await screen.findByRole("link", { name: /^(Setup|Настройка): 5/ }));
    state = "AWAITING_APPROVAL";
    expect(await screen.findByRole("link", { name }, { timeout: 10_000 })).toHaveAttribute("href", "/approvals/a1");
  });

  it("offers another try after a failed one", async () => {
    panel({ ...ready, guide: { repository, sampleTaskId: "t9" } });
    server.use(http.get("/api/tasks/t9", () => json(task("FAILED"))));
    await renderApp("/setup");
    expect(await screen.findByText(/The last try did not work out/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "See what happened" })).toHaveAttribute("href", "/tasks/t9");
    expect(screen.getByRole("button", { name: "Start it again" })).toBeEnabled();
  });

  it("is finished once a task reached a pull request, whatever else changed", async () => {
    panel({ ...ready, runners: [runner({ availability: "unreachable" })], guide: { repository, hasPullRequest: true, sampleTaskId: "t9" } });
    server.use(http.get("/api/tasks/t9", () => json(task("VERIFYING", [{ url: "https://github.com/acme/online-shop/pull/1" }]))));
    const { container } = await renderApp("/setup");
    expect(await screen.findByRole("heading", { level: 1, name: "Your first task is done!" })).toBeInTheDocument();
    expect(document.querySelector("svg.kibi")).toHaveAttribute("data-mood", "success");
    expect(await screen.findByRole("link", { name: "Open the task" })).toHaveAttribute("href", "/tasks/t9");
    expect(screen.getByRole("link", { name: "See the changes on GitHub" })).toHaveAttribute("href", "https://github.com/acme/online-shop/pull/1");
    expect(screen.queryByRole("link", { name: /^Setup: / })).not.toBeInTheDocument();
    await expectAccessible(container);
  });

  it("opens the step an address names; one opened too early leads back", async () => {
    panel();
    await renderApp("/setup?step=task");
    expect(await screen.findByText(/needs a repository that GitHub has confirmed/)).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Open “Choose a repository”" }));
    await user.click(await screen.findByRole("button", { name: "Open “Connect GitHub”" }));
    await waitFor(() => expect(toggle(/^Connect GitHub ?To do/)).toHaveFocus());
  });

  it("is in Russian too", async () => {
    panel();
    const { container } = await renderApp("/setup", "ru");
    expect(await screen.findByRole("heading", { level: 1, name: "Запустим первую задачу" })).toBeInTheDocument();
    expect(screen.getByText("Готово шагов: 1 из 6")).toBeInTheDocument();
    expect(screen.getByText("Не получается?")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("is not available to members", async () => {
    panel({ me: { ...owner, role: "user" } });
    await renderApp("/setup");
    expect(await screen.findByRole("heading", { level: 1, name: "Only for the Owner" })).toBeInTheDocument();
  });
});

describe("reminders of an unfinished setup", () => {
  let restore = () => {};
  afterEach(() => restore());

  it.each([["en", "Setup: 3 of 6 Next: add a machine"], ["ru", "Настройка: 3 из 6 Дальше: добавить машину"]] as const)("the menu says how far it is and what is next: %s", async (lang, name) => {
    restore = stubViewport(1280);
    panel(connected);
    await renderApp("/projects", lang);
    const card = await screen.findByRole("link", { name });
    expect(card).toHaveAttribute("href", "/setup");
    expect(card.closest("nav")).not.toBeNull();
  });

  it("on a phone it is in “More”, which closes when it is chosen", async () => {
    panel(connected);
    await renderApp("/projects");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "More" }));
    const sheet = await screen.findByRole("dialog", { name: "More" });
    await user.click(await within(sheet).findByRole("link", { name: /^Setup: 3 of 6/ }));
    expect(await screen.findByRole("heading", { level: 1, name: "Let's run your first task" })).toBeInTheDocument();
    expect(screen.queryByRole("dialog", { name: "More" })).not.toBeInTheDocument();
  });

  it.each([["hidden", { dismissed: true }], ["finished", { hasPullRequest: true }]])("the menu is quiet once the guide is %s", async (_name, guide) => {
    restore = stubViewport(1280);
    panel({ ...connected, guide });
    let asked = 0;
    server.use(http.get("/api/network/runner-checks", () => ((asked += 1), json([]))));
    await renderApp("/projects");
    expect(await screen.findByRole("heading", { level: 1, name: "Projects" })).toBeInTheDocument();
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.queryByRole("link", { name: /^Setup: / })).not.toBeInTheDocument();
    expect(asked).toBe(0);
  });

  it("the Overview lists the steps, each leading to its place, and can be hidden for good", async () => {
    restore = stubViewport(1280);
    const state = panel(connected);
    server.use(http.post("/api/setup/guide/dismiss", () => json((state.guide = guideOf({ dismissed: true, repository })))));
    const { container } = await renderApp("/");
    const banner = await screen.findByRole("region", { name: "Finish setup 3/6" });
    const list = within(banner).getByRole("list", { name: "Setup checklist" });
    expect(list.querySelector(".badge")).toBeNull(); // KIN-681: a neutral state is a plain word
    expect(list).toHaveTextContent("To do");
    expect(within(list).getAllByRole("listitem").map((li) => li.textContent)).toEqual([
      "Owner accountDone", "Connect GitHubDone", "Choose a repositoryDone", "Add a machineTo do", "Sign in to Claude Code or CodexTo do", "Run the first taskTo do",
    ]);
    expect(within(list).getByRole("link", { name: "Add a machine" })).toHaveAttribute("href", "/setup?step=machine");
    // KIN-185: the shared Meter (brand track and fill), with the count as its value text.
    expect(within(banner).getByRole("progressbar", { name: "Finish setup 3/6" })).toHaveAttribute("aria-valuetext", "3 of 6 steps done");
    expect(within(banner).getByRole("link", { name: "Continue setup" })).toHaveAttribute("href", "/setup");
    await expectAccessible(container);
    await userEvent.setup().click(within(banner).getByRole("button", { name: "Hide the step-by-step setup" }));
    await waitFor(() => expect(screen.queryByRole("region", { name: /Finish setup/ })).not.toBeInTheDocument());
    await waitFor(() => expect(screen.queryByRole("link", { name: /^Setup: / })).not.toBeInTheDocument());
    await expectStatus("Step-by-step setup hidden.");
  });

  it("are never shown to members", async () => {
    let asked = false;
    panel({ me: { ...owner, role: "user" } });
    server.use(http.get("/api/setup/guide", () => ((asked = true), apiError(403, "forbidden"))));
    await renderApp("/");
    expect(await screen.findByRole("heading", { level: 1, name: "Overview" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: /Finish setup/ })).not.toBeInTheDocument();
    expect(asked).toBe(false);
  });
});
