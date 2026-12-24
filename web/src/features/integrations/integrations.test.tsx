import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { describe, expect, it } from "vitest";
import type { ConnectionCheck, GitHubApp, Integrations, Me, Project, ProjectIntegrations, YouTrackConnection } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";

const TOKEN = "perm:cm9vdA==.NDQtMQ==.s3cr3tT0kenValue";
const alpha: Project = { id: "p1", slug: "alpha", name: "Alpha", createdAt: "2026-11-24T10:00:00Z", myRole: "owner" };

/** A 422 as the API sends it: the validation code travels in message. */
const invalid = (code: string, field: string) => HttpResponse.json({ error: "validation", message: code, field }, { status: 422 });

function connection(over: Partial<YouTrackConnection> = {}): YouTrackConnection {
  return {
    baseUrl: "https://acme.youtrack.cloud",
    token: { set: true, updatedAt: "2026-11-24T10:00:00Z" },
    updatedAt: "2026-11-24T10:00:00Z",
    check: { status: "none", requestedAt: null, checkedAt: null },
    ...over,
  };
}

describe("integrations page (owner)", () => {
  it("connects YouTrack write-only and tests the connection in the background", async () => {
    let state: Integrations = { github: null, youtrack: null };
    const bodies: unknown[] = [];
    let polls = 0;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/integrations", () => {
        if (state.youtrack?.check.status === "pending" && ++polls >= 1) {
          state = { github: null, youtrack: connection({ check: { status: "ok", detail: "robot", requestedAt: "2026-11-24T10:00:00Z", checkedAt: "2026-11-24T10:00:01Z" } }) };
        }
        return json(state);
      }),
      http.put("/api/integrations/youtrack", async ({ request }) => {
        bodies.push(await request.json());
        state = { github: null, youtrack: connection() };
        return json(state.youtrack);
      }),
      http.post("/api/integrations/youtrack/check", () => {
        state = { github: null, youtrack: connection({ check: { status: "pending", requestedAt: "2026-11-24T10:00:00Z", checkedAt: null } }) };
        return json(state.youtrack, 202);
      }),
    );
    const { container, client } = await renderApp("/integrations");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { level: 1, name: "Integrations" })).toBeInTheDocument();
    const card = await screen.findByRole("region", { name: "YouTrack" });
    expect(within(card).getByText(/built-in board works without it/)).toBeInTheDocument();
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument(); // KIN-279: the form opens from the button
    await expectAccessible(container);

    await user.click(within(card).getByRole("button", { name: "Set up YouTrack" }));
    await expectAccessible(screen.getByRole("dialog", { name: "YouTrack connection" }));
    await user.click(screen.getByRole("button", { name: "Save connection" }));
    expect(screen.getByLabelText("Base URL")).toHaveFocus();
    expect(screen.getByLabelText("Permanent token")).toHaveAttribute("aria-invalid", "true");

    await fill(user, screen.getByLabelText("Base URL"), "https://acme.youtrack.cloud");
    const tokenInput = screen.getByLabelText("Permanent token");
    expect(tokenInput).toHaveClass("masked"); // hidden on screen, and no password field (KIN-383)
    await fill(user, tokenInput, TOKEN);
    await user.click(screen.getByRole("button", { name: "Save connection" }));
    await expectStatus("YouTrack connection saved.");
    expect(await screen.findByText("Connected as robot.")).toBeInTheDocument(); // KIN-351: saving tests it
    expect(bodies).toEqual([{ baseUrl: "https://acme.youtrack.cloud", token: TOKEN }]);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(document.body.innerHTML).not.toContain(TOKEN);
    // Opened again, the form says that a token is set and does not show it.
    await user.click(within(card).getByRole("button", { name: "Set up YouTrack" }));
    expect(screen.getByLabelText("Permanent token")).toHaveValue("");
    expect(screen.getByText(/Token set, updated/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(JSON.stringify(client.getMutationCache().getAll().map((m) => m.state))).not.toContain(TOKEN);

    await user.click(screen.getByRole("button", { name: "Test connection" }));
    expect(await screen.findByText("Testing…")).toBeInTheDocument();
    expect(await screen.findByText("Connected as robot.")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("shows server validation next to the field and keeps the token out of the next save", async () => {
    const bodies: unknown[] = [];
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/integrations", () =>
        json({ github: null, youtrack: connection({ check: { status: "failed", code: "unauthorized", detail: "HTTP 401", requestedAt: null, checkedAt: "2026-11-24T10:00:01Z" } }) }),
      ),
      http.put("/api/integrations/youtrack", async ({ request }) => {
        bodies.push(await request.json());
        return invalid("base_url_scheme", "baseUrl");
      }),
    );
    await renderApp("/integrations");
    const user = userEvent.setup();
    expect(await screen.findByText(/YouTrack rejected the token/)).toBeInTheDocument();
    expect(within(screen.getByRole("region", { name: "YouTrack" })).getByText("Check failed")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Set up YouTrack" }));
    const url = await screen.findByLabelText("Base URL");
    expect(url).toHaveValue("https://acme.youtrack.cloud");
    await user.clear(url);
    await fill(user, url, "ftp://acme");
    await user.click(screen.getByRole("button", { name: "Save connection" }));
    expect(await screen.findByText("Use an http:// or https:// address.")).toBeInTheDocument();
    expect(url).toHaveFocus();
    expect(bodies).toEqual([{ baseUrl: "ftp://acme", token: "" }]);
  });

  const candidate = (check: Partial<ConnectionCheck>) => ({ baseUrl: "https://new.youtrack.cloud", check: { status: "failed", requestedAt: null, checkedAt: null, ...check } as ConnectionCheck });

  it("keeps the working connection while a new one is tested, and says when it is refused (KIN-589)", async () => {
    const ok = connection({ check: { status: "ok", detail: "robot", requestedAt: null, checkedAt: "2026-11-24T10:00:01Z" }, projects: [{ id: "p1", name: "Alpha", shortName: "KIN" }], candidate: null });
    let state: Integrations = { github: null, youtrack: ok };
    let polls = 0;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/integrations", () => {
        if (state.youtrack?.candidate?.check.status === "pending" && ++polls > 1) state = { github: null, youtrack: { ...ok, candidate: candidate({ code: "unauthorized", detail: "HTTP 401" }) } };
        return json(state);
      }),
      http.put("/api/integrations/youtrack", () => {
        state = { github: null, youtrack: { ...ok, candidate: candidate({ status: "pending" }) } };
        return json(state.youtrack);
      }),
    );
    const { container } = await renderApp("/integrations");
    const user = userEvent.setup();
    const card = await screen.findByRole("region", { name: "YouTrack" });
    await user.click(within(card).getByRole("button", { name: "Set up YouTrack" }));
    const dialog = screen.getByRole("dialog", { name: "YouTrack connection" });
    expect(within(dialog).getByRole("list", { name: "Projects that use this connection" })).toHaveTextContent("Alpha (KIN)");
    expect(within(dialog).getByText(/keeps the old ones until YouTrack accepts it/)).toBeInTheDocument();
    await expectAccessible(dialog);
    await user.clear(within(dialog).getByLabelText("Base URL"));
    await fill(user, within(dialog).getByLabelText("Base URL"), "https://new.youtrack.cloud");
    await fill(user, within(dialog).getByLabelText("Permanent token"), TOKEN);
    await user.click(within(dialog).getByRole("button", { name: "Save connection" }));
    await expectStatus("YouTrack is checking the new settings. Until then the old ones are used.");
    expect(within(card).getByText(/Testing the new settings for https:\/\/new\.youtrack\.cloud/)).toBeInTheDocument();
    expect(await within(card).findByRole("heading", { name: "The new settings are not in use" }, { timeout: 10_000 })).toBeInTheDocument();
    expect(within(card).getByText(/new\.youtrack\.cloud: YouTrack rejected the token/)).toBeInTheDocument();
    expect(within(card).getByText("Connected as robot.")).toBeInTheDocument();
    expect(within(card).getByText("https://acme.youtrack.cloud")).toBeInTheDocument();
    expect(document.body.innerHTML).not.toContain(TOKEN);
    await expectAccessible(container);
  });

  it("says that YouTrack at the new address did not answer (KIN-589)", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/integrations", () => json({ github: null, youtrack: connection({ candidate: candidate({ code: "timeout" }) }) })),
    );
    await renderApp("/integrations", "ru");
    expect(await screen.findByText("YouTrack (https://new.youtrack.cloud) не ответил за 2 минуты.")).toBeInTheDocument();
  });

  it("names the projects a disconnection touches, the first eight of many, and links each project's two places (KIN-589)", async () => {
    const projects = Array.from({ length: 10 }, (_, n) => ({ id: `p${n + 1}`, name: n ? `Project ${n + 1}` : "Alpha", shortName: `K${n + 1}` }));
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha, { ...alpha, id: "p99", name: "Beta" }])),
      http.get("/api/integrations", () => json({ github: null, youtrack: connection({ projects }) })),
    );
    await renderApp("/integrations");
    const user = userEvent.setup();
    expect(await screen.findByRole("link", { name: "Repositories, project Alpha" })).toHaveAttribute("href", "/projects/p1/repositories");
    expect(screen.getByRole("link", { name: "YouTrack: K1, project Alpha" })).toHaveAttribute("href", "/projects/p1/tracker#youtrack");
    expect(screen.getByRole("link", { name: "YouTrack: not linked, project Beta" })).toHaveAttribute("href", "/projects/p99/tracker#youtrack");
    await user.click(screen.getByRole("button", { name: "More actions: YouTrack" }));
    await user.click(screen.getByRole("menuitem", { name: "Disconnect" }));
    const list = within(screen.getByRole("alertdialog")).getByRole("list", { name: "Projects that use this connection" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(9);
    expect(list).toHaveTextContent("and 2 more");
  });

  it("disconnects after confirmation", async () => {
    let state: Integrations = { github: null, youtrack: connection() };
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/integrations", () => json(state)),
      http.delete("/api/integrations/youtrack", () => {
        state = { github: null, youtrack: null };
        return new Response(null, { status: 204 });
      }),
    );
    await renderApp("/integrations");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "More actions: YouTrack" }));
    await user.click(screen.getByRole("menuitem", { name: "Disconnect" }));
    const dialog = screen.getByRole("alertdialog", { name: "Disconnect YouTrack?" });
    await user.click(within(dialog).getByRole("button", { name: "Disconnect" }));
    await expectStatus("YouTrack disconnected.");
    expect(screen.queryByText("https://acme.youtrack.cloud")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "More actions: YouTrack" })).not.toBeInTheDocument();
    expect(document.body).not.toHaveFocus();
  });

  it("is in Russian", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/integrations", () => json({ github: null, youtrack: null })),
    );
    const { container } = await renderApp("/integrations", "ru");
    expect(await screen.findByRole("heading", { level: 1, name: "Интеграции" })).toBeInTheDocument();
    await expectAccessible(container);
    await userEvent.setup().click(await screen.findByRole("button", { name: "Настроить YouTrack" }));
    expect(screen.getByLabelText("Постоянный токен")).toBeInTheDocument();
  });

  it("is hidden from non-owners", async () => {
    const member: Me = { ...owner, id: "u2", login: "bob", role: "user" };
    server.use(
      http.get("/api/auth/me", () => json(member)),
      http.get("/api/projects", () => json([])),
    );
    await renderApp("/integrations");
    expect(await screen.findByRole("heading", { level: 1, name: "Only for the Owner" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Integrations" })).not.toBeInTheDocument();
  });
});

describe("project integrations (owner)", () => {
  it("binds a YouTrack project and manages repositories", async () => {
    let state: ProjectIntegrations = { projectId: "p1", youtrackProject: "", youtrackLink: "", repositories: [] };
    const repo = {
      id: "r1",
      owner: "acme",
      name: "web",
      fullName: "acme/web",
      integrationBranch: "dev",
      protectedBranches: ["main", "master"],
      createdAt: "2026-11-24T10:00:00Z",
      updatedAt: "2026-11-24T10:00:00Z",
      github: { installed: false, defaultBranch: "", protection: "unknown" as const, unprotected: [], sync: { status: "none" as const, requestedAt: null, checkedAt: null } },
    };
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects/p1", () => json(alpha)),
      http.get("/api/projects/p1/members", () => json([])),
      http.get("/api/projects/p1/youtrack", () => json({ connected: true, binding: null, status: "ok", lastPolledAt: null, recent: [] })),
      http.get("/api/projects/p1/integrations", () => json(state)),
      http.put("/api/projects/p1/integrations/youtrack", async ({ request }) => {
        const { shortName } = (await request.json()) as { shortName: string };
        state = { ...state, youtrackProject: shortName.toUpperCase() };
        return json(state);
      }),
      http.post("/api/projects/p1/repositories/batch", async ({ request }) => {
        const body = (await request.json()) as { repositories: { owner: string; name: string; integrationBranch: string }[] };
        if (body.repositories[0]!.integrationBranch === "main") return invalid("branch_protected", "integrationBranch");
        state = { ...state, repositories: [repo] };
        return json({ repositories: [repo] }, 201);
      }),
      http.put("/api/projects/p1/repositories/r1", async ({ request }) => {
        const { integrationBranch, testCommand } = (await request.json()) as { integrationBranch: string; testCommand: string };
        if (testCommand.includes("\n")) return invalid("test_command_format", "testCommand");
        state = { ...state, repositories: [{ ...repo, integrationBranch, testCommand }] };
        return json(state.repositories[0]);
      }),
      http.delete("/api/projects/p1/repositories/r1", () => {
        state = { ...state, repositories: [] };
        return new Response(null, { status: 204 });
      }),
    );
    const first = await renderApp("/projects/p1/tracker");
    const user = userEvent.setup();
    const youtrack = await screen.findByRole("region", { name: "YouTrack project" });
    await user.click(await within(youtrack).findByRole("button", { name: "Choose a YouTrack project" }));
    const link = screen.getByRole("dialog");
    await fill(user, await within(link).findByLabelText("Short name in YouTrack"), "kin");
    await user.click(within(link).getByRole("button", { name: "Save YouTrack project" }));
    await expectStatus("Alpha is linked to YouTrack project KIN.");
    expect(await within(youtrack).findByText("KIN")).toBeInTheDocument();
    first.unmount();

    const { container } = await renderApp("/projects/p1/repositories");
    const section = await screen.findByRole("region", { name: "Repositories" });
    expect(await within(section).findByText("No repositories yet")).toBeInTheDocument();
    await expectAccessible(container);

    await user.click(within(section).getByRole("button", { name: "Add repositories" }));
    const add = screen.getByRole("dialog", { name: "Add repositories" });
    await fill(user, await within(add).findByLabelText("Owner"), "acme"); // the App reaches none: typed by hand
    await fill(user, within(add).getByLabelText("Repository"), "web");
    const branch = within(add).getByLabelText("Integration branch");
    expect(branch).toHaveValue("dev");
    await user.clear(branch);
    await fill(user, branch, "main");
    await user.click(within(add).getByRole("button", { name: "Add repository" }));
    expect(await within(add).findByText("main and master are protected; choose another branch.")).toBeInTheDocument();
    await user.clear(branch);
    await fill(user, branch, "dev");
    await user.click(within(add).getByRole("button", { name: "Add repository" }));
    await expectStatus("acme/web added.");
    const row = (await within(section).findByRole("cell", { name: "acme/web" })).closest("tr")!;
    await user.click(within(row).getByRole("button", { name: "Details: acme/web" }));
    expect(within(section).getByText(/main, master/)).toBeInTheDocument();
    expect(within(section).getByText("Not configured")).toBeInTheDocument(); // KIN-35: no test command yet

    await user.click(within(row).getByRole("button", { name: "Edit acme/web" }));
    const editor = screen.getByRole("dialog", { name: "Edit acme/web" });
    const edit = within(editor).getByLabelText("Integration branch");
    await user.clear(edit);
    await fill(user, edit, "next");
    await fill(user, within(editor).getByLabelText("Test command"), "make test");
    await user.click(within(editor).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(within(section).getByRole("cell", { name: "next" })).toBeInTheDocument());
    expect(within(section).getByText("make test")).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();

    const row2 = within(section).getByRole("cell", { name: "acme/web" }).closest("tr")!;
    await user.click(within(row2).getByRole("button", { name: "More actions: acme/web" }));
    await user.click(screen.getByRole("menuitem", { name: "Remove" }));
    const dialog = screen.getByRole("alertdialog", { name: "Remove acme/web from Alpha?" });
    await user.click(within(dialog).getByRole("button", { name: "Remove" }));
    await expectStatus("acme/web removed.");
    expect(await within(section).findByText("No repositories yet")).toBeInTheDocument();
  });
});

const PEM = "-----BEGIN RSA PRIVATE KEY-----\nMIIEsecretkeymaterial\n-----END RSA PRIVATE KEY-----";
const HOOK = "whsec-0123456789abcdef";

function githubApp(over: Partial<GitHubApp> = {}): GitHubApp {
  return {
    appId: 42,
    privateKey: { set: true, updatedAt: "2026-11-24T10:00:00Z" },
    webhookSecret: { set: true, updatedAt: "2026-11-24T10:00:00Z" },
    updatedAt: "2026-11-24T10:00:00Z",
    check: { status: "none", requestedAt: null, checkedAt: null },
    lastDeliveryAt: null,
    ...over,
  };
}

describe("GitHub App (owner)", () => {
  it("configures the App write-only, explains minimal permissions and tests it in the background", async () => {
    let state: Integrations = { youtrack: null, github: null };
    const bodies: unknown[] = [];
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/integrations", () => {
        if (state.github?.check.status === "pending") {
          state = { ...state, github: githubApp({ check: { status: "ok", detail: "kindev-bot", requestedAt: null, checkedAt: "2026-11-24T10:00:01Z" } }) };
        }
        return json(state);
      }),
      http.put("/api/integrations/github", async ({ request }) => {
        const body = (await request.json()) as { appId: string };
        bodies.push(body);
        if (body.appId === "x") return invalid("app_id_format", "appId");
        state = { ...state, github: githubApp() };
        return json(state.github);
      }),
      http.post("/api/integrations/github/check", () => {
        state = { ...state, github: githubApp({ check: { status: "pending", requestedAt: "2026-11-24T10:00:00Z", checkedAt: null } }) };
        return json(state.github, 202);
      }),
    );
    const { container, client } = await renderApp("/integrations");
    const user = userEvent.setup();
    const section = await screen.findByRole("region", { name: "GitHub" });
    expect(await within(section).findByText("Not set up")).toBeInTheDocument();
    await expectAccessible(container);
    await user.click(within(section).getByRole("button", { name: "Connect by hand" }));
    const dialog = screen.getByRole("dialog", { name: "Connect by hand" });
    await user.click(within(dialog).getByText("How to set up the GitHub App"));
    expect(within(dialog).getByText("Contents: read and write")).toBeInTheDocument();
    expect(within(dialog).getByText(/^Administration: read and write — only for the GitHub Actions runners/)).toBeInTheDocument();
    expect(within(dialog).getByText(/Do not grant Workflows/)).toBeInTheDocument();
    expect(within(dialog).getByText(`${window.location.origin}/api/webhooks/github`)).toBeInTheDocument();
    await expectAccessible(dialog);

    await user.click(within(dialog).getByRole("button", { name: "Save GitHub App" }));
    expect(within(dialog).getByLabelText("App ID")).toHaveFocus();
    expect(within(dialog).getByLabelText("Private key")).toHaveAttribute("aria-invalid", "true");

    await fill(user, within(dialog).getByLabelText("App ID"), "x");
    await fill(user, within(dialog).getByLabelText("Private key"), PEM);
    const secret = within(dialog).getByLabelText("Webhook secret");
    expect(secret).toHaveClass("masked");
    await fill(user, secret, HOOK);
    await user.click(within(dialog).getByRole("button", { name: "Save GitHub App" }));
    expect(await within(dialog).findByText("Enter the numeric App ID from the App's settings page.")).toBeInTheDocument();
    expect(within(dialog).getByLabelText("Private key")).toHaveValue(PEM); // never clear what the user typed

    await user.clear(within(dialog).getByLabelText("App ID"));
    await fill(user, within(dialog).getByLabelText("App ID"), "42");
    await user.click(within(dialog).getByRole("button", { name: "Save GitHub App" }));
    await expectStatus("GitHub App saved. Testing the connection.");
    expect(bodies.at(-1)).toEqual({ appId: "42", privateKey: PEM, webhookSecret: HOOK });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(document.body).not.toHaveFocus();
    expect(document.body.innerHTML).not.toContain("secretkeymaterial");
    expect(document.body.innerHTML).not.toContain(HOOK);
    expect(JSON.stringify(client.getMutationCache().getAll().map((m) => m.state))).not.toContain(HOOK);
    const connected = screen.getByRole("region", { name: "GitHub" });
    expect(within(connected).getByText("No webhook received yet.")).toBeInTheDocument();

    // KIN-351: saving tests the connection; nobody has to find the button.
    expect(await within(connected).findByText("Authenticated as kindev-bot.")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("makes the webhook secret and shows it once, to copy to GitHub (KIN-351)", async () => {
    const bodies: { webhookSecret: string }[] = [];
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/integrations", () => json({ youtrack: null, github: null })),
      http.put("/api/integrations/github", async ({ request }) => {
        bodies.push((await request.json()) as { webhookSecret: string });
        return json(githubApp());
      }),
      // The test could not start: the saved App stands.
      http.post("/api/integrations/github/check", () => json({ error: "internal", message: "x" }, 500)),
    );
    await renderApp("/integrations");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Connect by hand" }));
    const dialog = screen.getByRole("dialog");
    await user.click(within(dialog).getByRole("button", { name: "Generate secret" }));
    const field = within(dialog).getByLabelText("Webhook secret");
    expect(field).toHaveAttribute("type", "text");
    const made = (field as HTMLInputElement).value;
    expect(made).toMatch(/^[\w-]{48}$/);
    expect(within(dialog).getAllByRole("button", { name: "Copy" })).toHaveLength(2); // the webhook address and the secret
    await expectAccessible(dialog);
    await fill(user, within(dialog).getByLabelText("App ID"), "42");
    await fill(user, within(dialog).getByLabelText("Private key"), PEM);
    await user.click(within(dialog).getByRole("button", { name: "Save GitHub App" }));
    await expectStatus("Saved, but the test did not start. Click Test App.");
    expect(bodies[0]?.webhookSecret).toBe(made);
    expect(document.body.innerHTML).not.toContain(made);
  });

  it("names the App's own button while the App is not tested (KIN-367)", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/integrations", () => json({ youtrack: null, github: githubApp() })),
    );
    await renderApp("/integrations");
    const name = (await screen.findByRole("button", { name: "Test App" })).textContent;
    expect(screen.getByText(`Click ${name}.`, { exact: false })).toBeVisible();
    expect(screen.queryByText("Click Test connection.", { exact: false })).not.toBeInTheDocument();
  });

  it.each([
    ["nothing connected", null, /GitHub is not connected yet/],
    ["a failed test", githubApp({ check: { status: "failed", code: "unauthorized", requestedAt: null, checkedAt: null } }), /has not passed its test/],
  ])("says before a repository is typed that GitHub cannot read it: %s (KIN-351)", async (_, app, text) => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects/p1", () => json(alpha)),
      http.get("/api/projects/p1/integrations", () => json({ projectId: "p1", youtrackProject: "", repositories: [] })),
      http.get("/api/github/repositories", () => json({ repositories: [] })),
      http.get("/api/integrations", () => json({ youtrack: null, github: app })),
    );
    await renderApp("/projects/p1/repositories");
    await userEvent.setup().click(await screen.findByRole("button", { name: "Add repositories" }));
    const dialog = screen.getByRole("dialog");
    expect(await within(dialog).findByText(text)).toBeInTheDocument();
    expect(within(dialog).getByRole("link", { name: "Open the GitHub connection" })).toHaveAttribute("href", "/integrations#github-title");
    await expectAccessible(dialog);
  });

  it("does not call GitHub unconnected beside the repositories it has read (KIN-351)", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects/p1", () => json(alpha)),
      http.get("/api/projects/p1/integrations", () => json({ projectId: "p1", youtrackProject: "", repositories: [] })),
      http.get("/api/github/repositories", () => json({ repositories: [{ fullName: "acme/web", private: true, archived: false, defaultBranch: "main" }] })),
      http.get("/api/integrations", () => json({ youtrack: null, github: null })),
    );
    await renderApp("/projects/p1/repositories");
    await userEvent.setup().click(await screen.findByRole("button", { name: "Add repositories" }));
    const dialog = screen.getByRole("dialog");
    expect(await within(dialog).findByRole("checkbox", { name: /acme\/web/ })).toBeInTheDocument();
    expect(within(dialog).queryByText(/GitHub is not connected/)).not.toBeInTheDocument();
  });

  it("is in Russian", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/integrations", () => json({ youtrack: null, github: githubApp({ lastDeliveryAt: "2026-11-24T10:00:00Z", lastEvent: "push" }) })),
    );
    const { container } = await renderApp("/integrations", "ru");
    const section = await screen.findByRole("region", { name: "GitHub" });
    expect(await within(section).findByText(/Последний вебхук: push/)).toBeInTheDocument();
    await expectAccessible(container);
    await userEvent.setup().click(within(section).getByRole("button", { name: "Настроить GitHub" }));
    expect(screen.getByLabelText("Закрытый ключ")).toBeInTheDocument();
  });

  it.each([
    {
      lang: "en" as const, key: "Private key", guide: "How to set up the GitHub App", link: "Open your GitHub Apps",
      path: /The whole \.pem file from Credentials → Key pairs; a client secret does not work\.$/, appId: /General page.*not the Client ID/,
      steps: [/GitHub App name.*Homepage URL/, /Enable the webhook/, /^Repository permissions/, /^Subscribe to events/, /Only on this account.*Create GitHub App/, /Credentials → Key pairs → New key \(not the Client secrets tab.*bottom of General → Generate a private key/, /App ID.*General/, /Install App in the App's menu/, /Save GitHub App\. Kindevai tests the connection at once/, /register the repository/],
      notes: [/existing App: Permissions & events/, /Installed GitHub Apps, or in an organisation/], error: /not a GitHub App private key.*client secret/i,
    },
    {
      lang: "ru" as const, key: "Закрытый ключ", guide: "Как настроить приложение GitHub", link: "Открыть ваши приложения GitHub",
      path: /PEM-файл из «Credentials → Key pairs» целиком; «client secret» не подойдёт\.$/, appId: /«General → About».*не «Client ID»/,
      steps: [/«GitHub App name».*«Homepage URL»/, /Включите вебхук/, /^Права на репозиторий/, /^Подпишитесь на события/, /«Only on this account».*«Create GitHub App»/, /«Credentials → Key pairs → New key» \(не вкладка «Client secrets».*внизу страницы «General → Private keys», кнопка «Generate a private key»/, /App ID.*«General → About»/, /«Install App» в меню приложения/, /«Сохранить приложение GitHub»\. Kindevai сразу проверит подключение/, /зарегистрируйте репозиторий/],
      notes: [/у существующего приложения — «Permissions & events»/, /«Settings → Applications → Installed GitHub Apps», у организации/], error: /не закрытый ключ приложения GitHub.*client secret/i,
    },
  ])("says where GitHub keeps the App's private key, also when replacing it ($lang)", async ({ lang, key, guide, link, path, appId, steps, notes, error }) => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/integrations", () => json({ youtrack: null, github: githubApp() })),
      http.put("/api/integrations/github", () => invalid("private_key_format", "privateKey")),
    );
    await renderApp("/integrations", lang);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: lang === "en" ? "Set up GitHub" : "Настроить GitHub" }));
    const section = screen.getByRole("dialog");
    const field = await within(section).findByLabelText(key);
    expect(field).toHaveAccessibleDescription(path);
    expect(within(section).getByLabelText("App ID")).toHaveAccessibleDescription(appId);
    expect(within(section).getByRole("link", { name: link })).toHaveAttribute("href", "https://github.com/settings/apps");
    await user.click(within(section).getByText(guide));
    // The README and the docs site list the same steps in the same order.
    const items = [...section.querySelectorAll("details ol > li")].map((li) => li.textContent);
    steps.forEach((step, i) => expect(items[i]).toMatch(step));
    for (const note of notes) expect(within(section).getByText(note)).toBeInTheDocument();

    await fill(user, field, "not-a-pem-client-secret");
    await user.click(within(section).getByRole("button", { name: lang === "en" ? "Save GitHub App" : "Сохранить приложение GitHub" }));
    expect(await within(section).findByText(error)).toBeInTheDocument();
    expect(field).toHaveAccessibleDescription(path); // the way to the right key stays next to the error
    await expectAccessible(section);
  });

  it("warns about unprotected main/master and refreshes a repository from GitHub", async () => {
    const base = {
      id: "r1",
      owner: "acme",
      name: "web",
      fullName: "acme/web",
      integrationBranch: "dev",
      protectedBranches: ["main", "master"],
      createdAt: "2026-11-24T10:00:00Z",
      updatedAt: "2026-11-24T10:00:00Z",
    };
    const done = { status: "ok" as const, detail: "unprotected", requestedAt: null, checkedAt: "2026-11-24T10:00:01Z" };
    let state: ProjectIntegrations = {
      projectId: "p1",
      youtrackProject: "",
      youtrackLink: "",
      repositories: [{ ...base, github: { installed: true, defaultBranch: "main", protection: "unprotected", unprotected: ["main"], sync: done } }],
    };
    let syncs = 0;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects/p1", () => json(alpha)),
      http.get("/api/projects/p1/members", () => json([])),
      http.get("/api/projects/p1/integrations", () => json(state)),
      http.post("/api/projects/p1/repositories/r1/sync", () => {
        syncs++;
        state = {
          ...state,
          repositories: [{ ...base, github: { installed: true, defaultBranch: "main", protection: "protected", unprotected: [], sync: done } }],
        };
        return json(state.repositories[0], 202);
      }),
    );
    const { container } = await renderApp("/projects/p1/repositories");
    const user = userEvent.setup();
    const row = (await screen.findByRole("cell", { name: "acme/web" })).closest("tr")!;
    expect(within(row).getByText("main not protected")).toBeInTheDocument();
    expect(screen.getByText("Not protected on GitHub: main. Add a branch ruleset or branch protection.")).toBeInTheDocument();
    await user.click(within(row).getByRole("button", { name: "Details: acme/web" }));
    expect(screen.getByText("App installed; default branch main.")).toBeInTheDocument();
    await expectAccessible(container);
    await user.click(within(row).getByRole("button", { name: "More actions: acme/web" }));
    await user.click(screen.getByRole("menuitem", { name: "Refresh" }));
    expect(await screen.findByText("main/master protected on GitHub.")).toBeInTheDocument();
    expect(syncs).toBe(1);
  });

  // KIN-319: a private repository on a Free plan. There is no rule to add, so the panel does not ask for one.
  it.each([
    ["en", "App installed; default branch main.", /^GitHub does not offer branch rules for private repositories on your plan, so nothing on GitHub stops a push to main or master\..*paid GitHub plan, make the repository public, or accept the risk\.$/],
    ["ru", "Приложение установлено; ветка по умолчанию main.", /^На вашем тарифе GitHub не даёт правил веток для приватных репозиториев, поэтому на стороне GitHub ничто не остановит прямую запись в main или master\..*платный тариф GitHub, сделать репозиторий публичным или принять этот риск\.$/],
  ] as const)("says that the plan has no branch rules instead of asking for a ruleset (%s)", async (lang, installed, text) => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects/p1", () => json(alpha)),
      http.get("/api/projects/p1/members", () => json([])),
      http.get("/api/projects/p1/integrations", () =>
        json({
          projectId: "p1",
          youtrackProject: "",
          repositories: [
            {
              id: "r1",
              owner: "acme",
              name: "web",
              fullName: "acme/web",
              integrationBranch: "dev",
              protectedBranches: ["main", "master"],
              createdAt: "2026-11-24T10:00:00Z",
              updatedAt: "2026-11-24T10:00:00Z",
              github: {
                installed: true,
                defaultBranch: "main",
                protection: "unprotected",
                unprotected: ["main"],
                noBranchRules: true,
                sync: { status: "ok", requestedAt: null, checkedAt: "2026-11-24T10:00:01Z" },
              },
            },
          ],
        }),
      ),
    );
    await renderApp("/projects/p1/repositories", lang);
    const row = (await screen.findByRole("cell", { name: "acme/web" })).closest("tr")!;
    const section = row.closest("section")!;
    expect(within(section).getByText(text)).toHaveClass("warning");
    await userEvent.click(within(row).getByRole("button", { name: /^(Details|Подробнее|Подробности): acme\/web$/ }));
    expect(within(section).getByText(installed)).toBeInTheDocument();
    expect(section).not.toHaveTextContent(/ruleset|branch protection/i);
  });

  it.each([
    ["HTTP 403, step: rules", /\(HTTP 403; while reading main and master and their rules\)/],
    ["HTTP 403", /\(HTTP 403\)/],
  ])("says at which step GitHub refused access: %s", async (detail, text) => {
    const github = { installed: false, defaultBranch: "", protection: "unknown", unprotected: [], sync: { status: "failed", code: "forbidden", detail, requestedAt: null, checkedAt: "2026-11-24T10:00:01Z" } };
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects/p1", () => json(alpha)),
      http.get("/api/projects/p1/integrations", () =>
        json({ projectId: "p1", youtrackProject: "", repositories: [{ id: "r1", owner: "acme", name: "web", fullName: "acme/web", integrationBranch: "dev", protectedBranches: ["main", "master"], github }] }),
      ),
    );
    await renderApp("/projects/p1/repositories");
    expect(await screen.findByText(/^acme\/web: GitHub did not let the App in\. Open the App's installation/)).toHaveTextContent(text);
  });

  it("explains a repository the App is not installed on", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects/p1", () => json(alpha)),
      http.get("/api/projects/p1/members", () => json([])),
      http.get("/api/projects/p1/integrations", () =>
        json({
          projectId: "p1",
          youtrackProject: "",
          repositories: [
            {
              id: "r1",
              owner: "acme",
              name: "web",
              fullName: "acme/web",
              integrationBranch: "dev",
              protectedBranches: ["main", "master"],
              createdAt: "2026-11-24T10:00:00Z",
              updatedAt: "2026-11-24T10:00:00Z",
              github: {
                installed: false,
                defaultBranch: "",
                protection: "unknown",
                unprotected: [],
                sync: { status: "failed", code: "not_installed", detail: "x", requestedAt: null, checkedAt: "2026-11-24T10:00:01Z" },
              },
            },
          ],
        }),
      ),
    );
    await renderApp("/projects/p1/repositories", "ru");
    const problem = await screen.findByText(/^acme\/web: У приложения нет доступа к этому репозиторию\. Добавьте репозиторий в установку приложения на GitHub, затем обновите его здесь\./);
    expect(within(problem).getByRole("link", { name: "Открыть подключение GitHub" })).toHaveAttribute("href", "/integrations#github-title"); // KIN-351
  });
});
