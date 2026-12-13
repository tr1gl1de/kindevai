import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { Me, Project, ProjectIntegrations, Runner, RunnerStatus } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";

const project: Project = { id: "p1", slug: "web", name: "Web", myRole: "owner", createdAt: "2026-12-01T10:00:00Z" };

const runner = (id: string, status: RunnerStatus): Runner => ({
  id, status, availability: "online", fingerprint: `SHA256:${id}`, publicKey: "k", hostname: id, os: "linux", arch: "amd64",
  version: "0.1.0", enrolledAt: "2026-12-01T10:00:00Z", approvedAt: null, disabledAt: null, revokedAt: null, lastSeenAt: null,
  projects: [], lastHeartbeatAt: null, capabilities: null,
});

const noRepos = (id: string): ProjectIntegrations => ({ projectId: id, youtrackProject: "", repositories: [] });
const oneRepo = (id: string): ProjectIntegrations => ({
  projectId: id, youtrackProject: "",
  repositories: [{
    id: "r1", owner: "acme", name: "web", fullName: "acme/web", integrationBranch: "dev", protectedBranches: ["main", "master"],
    createdAt: "2026-12-01T10:00:00Z", updatedAt: "2026-12-01T10:00:00Z",
    github: { installed: true, defaultBranch: "main", protection: "unprotected", unprotected: ["main"],
      sync: { status: "ok", requestedAt: null, checkedAt: null } },
  }],
});
const githubApp = {
  appId: 42, privateKey: { set: true, updatedAt: null }, webhookSecret: { set: true, updatedAt: null }, updatedAt: "2026-12-01T10:00:00Z",
  check: { status: "ok", detail: "kindevai", requestedAt: null, checkedAt: null }, lastDeliveryAt: null,
};

function signedIn(me: Me = owner) {
  server.use(http.get("/api/auth/me", () => json(me)));
}

/** A guide that was not dismissed and an installation with the given projects / runners / GitHub. */
function installation({ projects = [] as Project[], runners = [] as Runner[], github = false, repos = false, publicUrl = "" } = {}) {
  server.use(
    http.get("/api/setup/guide", () => json({ dismissed: false, dismissedAt: null, hasRepository: repos, publicUrl })),
    http.get("/api/projects", () => json(projects)),
    http.get("/api/runners", () => json(runners)),
    http.get("/api/integrations", () => json({ youtrack: null, github: github ? githubApp : null })),
    http.get("/api/projects/:id/integrations", ({ params }) => json(repos ? oneRepo(params.id as string) : noRepos(params.id as string))),
  );
}

const stepButton = (name: RegExp) => within(screen.getByRole("navigation", { name: "Setup steps" })).getByRole("button", { name });

describe("setup guide", () => {
  it("resumes at the first incomplete step with statuses from the real state", async () => {
    signedIn();
    installation({ projects: [project], runners: [runner("box", "approved")] });
    const { container } = await renderApp("/setup");
    expect(await screen.findByRole("heading", { level: 1, name: "Let's set up Kindevai" })).toBeInTheDocument();
    expect(screen.getByText("Collective intelligence. Individual care.")).toBeInTheDocument();
    expect(screen.getByText("2 of 4 done")).toBeInTheDocument();
    expect(stepButton(/Project/)).toHaveTextContent("Done");
    expect(stepButton(/Repository/)).toHaveAttribute("aria-current", "step");
    expect(stepButton(/Runner/)).toHaveTextContent("Done");
    expect(stepButton(/Telegram/)).toHaveTextContent("To do");
    expect(screen.getByRole("heading", { level: 2, name: "Step 2. Repository" })).toBeInTheDocument();
    // No GitHub App yet: its form is part of the step, the repository form follows.
    expect(screen.getByRole("form", { name: /GitHub App/i })).toBeInTheDocument();
    expect(await screen.findByRole("form", { name: "Add repository" })).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("skips a step, marks it skipped and lets the owner come back to it", async () => {
    signedIn();
    installation();
    await renderApp("/setup");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { level: 2, name: "Step 1. Project" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Skip for now" }));
    const step2 = await screen.findByRole("heading", { level: 2, name: "Step 2. Repository" });
    expect(step2).toHaveFocus();
    expect(stepButton(/Project/)).toHaveTextContent("Skipped");
    expect(screen.getByText(/Create one first/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Go to the project step" }));
    expect(await screen.findByRole("heading", { level: 2, name: "Step 1. Project" })).toHaveFocus();
    expect(stepButton(/Repository/)).toHaveTextContent("Skipped");
  });

  it("creates the project in place and marks the step done from the reloaded state", async () => {
    signedIn();
    const projects: Project[] = [];
    let body: unknown;
    installation();
    server.use(
      http.get("/api/projects", () => json(projects)),
      http.post("/api/projects", async ({ request }) => {
        body = await request.json();
        projects.push(project);
        return json(project, 201);
      }),
    );
    await renderApp("/setup");
    const user = userEvent.setup();
    await fill(user, await screen.findByLabelText("Name"), "Web");
    await user.click(screen.getByRole("button", { name: "Create project" }));
    await waitFor(() => expect(stepButton(/Project/)).toHaveTextContent("Done"));
    expect(body).toEqual({ name: "Web", slug: "web" });
    expect(screen.getByText("Your project is ready.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Continue" })).toBeInTheDocument();
  });

  it("shows the field error from the API without leaving the step", async () => {
    signedIn();
    installation();
    server.use(http.post("/api/projects", () => apiError(409, "slug_taken")));
    await renderApp("/setup");
    const user = userEvent.setup();
    await fill(user, await screen.findByLabelText("Name"), "Web");
    await user.click(screen.getByRole("button", { name: "Create project" }));
    await waitFor(() => expect(screen.getByLabelText("URL name")).toHaveAttribute("aria-invalid", "true"));
  });

  it("issues a token, waits for the runner to appear and approves it", async () => {
    signedIn();
    let runners: Runner[] = [];
    let approved: unknown;
    installation({ projects: [project], github: true, repos: true });
    server.use(
      http.get("/api/runners", () => json(runners)),
      http.post("/api/runners/enrollment-tokens", () => {
        // The machine enrolls after the token was handed out; the next poll sees it.
        setTimeout(() => (runners = [runner("build-box", "pending")]), 0);
        return json({ enrollmentToken: { id: "t1", state: "pending", createdAt: "2026-12-07T10:00:00Z", expiresAt: "2026-12-07T11:00:00Z" }, token: "secret-token", install: { server: "", version: "", ciWorkloads: false } }, 201);
      }),
      http.post("/api/runners/:id/approve", async ({ request }) => {
        approved = await request.json();
        runners = [runner("build-box", "approved")];
        return json(runners[0]);
      }),
    );
    await renderApp("/setup");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { level: 2, name: "Step 3. Runner" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Create enrollment token" }));
    expect(await screen.findByText("secret-token")).toBeInTheDocument();
    const cmd = screen.getByText(/install\.sh \| sh -s -- runner --server http:\/\/localhost/);
    expect(cmd.textContent).not.toContain("secret-token");
    expect(screen.getByText(/Waiting for the runner to connect/)).toBeInTheDocument();
    // The page polls the runner list (every 3 s) until the machine shows up.
    expect(await screen.findByText("build-box connected and waits for your approval.", undefined, { timeout: 8000 })).toBeInTheDocument();
    expect(screen.getByText("SHA256:build-box")).toBeInTheDocument();
    await user.click(screen.getByRole("checkbox", { name: "Web" }));
    await user.click(screen.getByRole("button", { name: "Approve machine" }));
    await waitFor(() => expect(stepButton(/Runner/)).toHaveTextContent("Done"));
    expect(approved).toEqual({ projectIds: ["p1"] });
    expect(screen.queryByText("secret-token")).not.toBeInTheDocument();
  });

  it("keeps the one-time token on screen when a background poll fails", async () => {
    signedIn();
    let polls = 0;
    installation({ projects: [project], github: true, repos: true });
    server.use(
      http.get("/api/runners", () => (++polls > 1 ? apiError(502, "bad_gateway") : json([]))),
      http.post("/api/runners/enrollment-tokens", () =>
        json({ enrollmentToken: { id: "t1", state: "pending", createdAt: "2026-12-07T10:00:00Z", expiresAt: "2026-12-07T11:00:00Z" }, token: "secret-token", install: { server: "", version: "", ciWorkloads: false } }, 201),
      ),
    );
    await renderApp("/setup");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Create enrollment token" }));
    expect(await screen.findByText("secret-token")).toBeInTheDocument();
    await waitFor(() => expect(polls).toBeGreaterThan(1), { timeout: 8000 });
    expect(screen.getByText("secret-token")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Try again" })).not.toBeInTheDocument();
  });

  it("explains that Telegram needs HTTPS when the dashboard is on plain HTTP", async () => {
    signedIn();
    installation({ projects: [project], github: true, repos: true, runners: [runner("box", "approved")] });
    await renderApp("/setup");
    expect(await screen.findByRole("heading", { level: 2, name: "Step 4. Telegram bot" })).toBeInTheDocument();
    expect(screen.getByRole("note")).toHaveTextContent(/only over HTTPS.*--public-url https/);
    expect(screen.getByLabelText("Bot token")).toHaveAttribute("type", "password");
  });

  it("shows the Mini App address from --public-url, not the browser address", async () => {
    signedIn();
    installation({ projects: [project], github: true, repos: true, runners: [runner("box", "approved")], publicUrl: "https://kindevai.example.com" });
    await renderApp("/setup");
    expect(await screen.findByRole("heading", { level: 2, name: "Step 4. Telegram bot" })).toBeInTheDocument();
    expect(screen.getByText("https://kindevai.example.com/")).toBeInTheDocument();
    expect(screen.queryByText(/localhost/)).not.toBeInTheDocument();
    expect(screen.queryByRole("note")).not.toBeInTheDocument();
  });

  it("shows no Mini App address without an HTTPS --public-url", async () => {
    signedIn();
    installation({ projects: [project], github: true, repos: true, runners: [runner("box", "approved")] });
    await renderApp("/setup");
    expect(await screen.findByRole("heading", { level: 2, name: "Step 4. Telegram bot" })).toBeInTheDocument();
    expect(screen.queryByText(/Mini App address for @BotFather/)).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Copy Mini App address" })).not.toBeInTheDocument();
  });

  it("marks the repository step from the server's check, however many projects there are", async () => {
    signedIn();
    const many = Array.from({ length: 30 }, (_, i): Project => ({ ...project, id: `p${i}`, slug: `p${i}`, name: `P${i}` }));
    let perProject = 0;
    installation({ projects: many, github: true, repos: true });
    server.use(http.get("/api/projects/:id/integrations", ({ params }) => ((perProject++), json(noRepos(params.id as string)))));
    await renderApp("/setup");
    expect(await screen.findByRole("heading", { level: 2, name: "Step 3. Runner" })).toBeInTheDocument();
    expect(stepButton(/Repository/)).toHaveTextContent("Done");
    expect(perProject).toBe(0);
  });

  it("opens the step named in the address", async () => {
    signedIn();
    installation({ projects: [project] });
    await renderApp("/setup?step=telegram");
    expect(await screen.findByRole("heading", { level: 2, name: "Step 4. Telegram bot" })).toBeInTheDocument();
    expect(stepButton(/Telegram/)).toHaveAttribute("aria-current", "step");
  });

  it("celebrates when every step is done", async () => {
    signedIn();
    installation({ projects: [project], github: true, repos: true, runners: [runner("box", "approved")] });
    server.use(
      http.get("/api/telegram/settings", () => json({ configured: true, botUsername: "kin_bot", appShortName: "app", tokenSet: true, updatedAt: null })),
      http.get("/api/telegram/link", () => json({ configured: true, identity: { telegramId: "1", username: "o", linkedAt: "2026-12-01T10:00:00Z" }, request: null })),
    );
    await renderApp("/setup");
    expect(await screen.findByRole("heading", { level: 2, name: "All set!" })).toBeInTheDocument();
    expect(screen.getByText("4 of 4 done")).toBeInTheDocument();
    // Kibi's success moment (KIN-162).
    expect(document.querySelector("svg.kibi")).toHaveAttribute("data-mood", "success");
  });

  it("is in Russian too", async () => {
    signedIn();
    installation();
    await renderApp("/setup", "ru");
    expect(await screen.findByRole("heading", { level: 1, name: "Настроим Kindevai" })).toBeInTheDocument();
    expect(screen.getByText("Коллективный интеллект. Индивидуальная забота.")).toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 2, name: "Шаг 1. Проект" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Пропустить пока" })).toBeInTheDocument();
  });

  it("is not available to members", async () => {
    signedIn({ ...owner, role: "user" });
    await renderApp("/setup");
    expect(await screen.findByRole("heading", { level: 1, name: /not found/i })).toBeInTheDocument();
  });
});

describe("first-run checklist on the overview", () => {
  it("lists the four steps from the real state, each linking to its wizard step", async () => {
    signedIn();
    installation({ projects: [project], runners: [runner("box", "approved")] });
    const { container } = await renderApp("/");
    const banner = await screen.findByRole("region", { name: "Finish setup 2/4" });
    const list = within(banner).getByRole("list", { name: "Setup checklist" });
    const items = within(list).getAllByRole("listitem");
    expect(items.map((li) => li.textContent)).toEqual(["ProjectDone", "RepositoryTo do", "RunnerDone", "Telegram botTo do"]);
    expect(within(list).getByRole("link", { name: "Repository" })).toHaveAttribute("href", "/setup?step=repository");
    expect(within(list).getByRole("link", { name: "Telegram bot" })).toHaveAttribute("href", "/setup?step=telegram");
    await expectAccessible(container);
  });

  it.each([
    ["en", "Link your Telegram", "To do", /^Finish setup/, "Step 4. Link your Telegram"],
    ["ru", "Привяжите свой Telegram", "Предстоит", /^Завершите настройку/, "Шаг 4. Привяжите свой Telegram"],
  ] as const)("names what is left when the bot is connected but the account is not linked: %s (KIN-298)", async (lng, label, todo, banner, heading) => {
    signedIn();
    installation({ projects: [project] });
    server.use(
      http.get("/api/telegram/settings", () => json({ configured: true, botUsername: "kin_bot", appShortName: "app", tokenSet: true, updatedAt: null })),
      http.get("/api/telegram/link", () => json({ configured: true, identity: null, request: null })),
    );
    await renderApp("/", lng);
    const card = await screen.findByRole("region", { name: banner });
    const link = within(card).getByRole("link", { name: label });
    expect(link.closest("li")).toHaveTextContent(`${label}${todo}`);
    await userEvent.setup().click(link);
    expect(await screen.findByRole("heading", { level: 2, name: heading })).toBeInTheDocument();
  });

  it("is in Russian too", async () => {
    signedIn();
    installation();
    await renderApp("/", "ru");
    const banner = await screen.findByRole("region", { name: "Завершите настройку 0/4" });
    expect(within(banner).getByRole("link", { name: "Проект" })).toHaveAttribute("href", "/setup?step=project");
  });

  it("shows progress on the overview, opens the guide and can be dismissed for good", async () => {
    signedIn();
    let dismissed = false;
    installation({ projects: [project] });
    server.use(
      http.get("/api/setup/guide", () => json({ dismissed, dismissedAt: null, hasRepository: false, publicUrl: "" })),
      http.post("/api/setup/guide/dismiss", () => {
        dismissed = true;
        return json({ dismissed: true, dismissedAt: "2026-12-07T10:00:00Z", hasRepository: false, publicUrl: "" });
      }),
    );
    const { container } = await renderApp("/");
    const banner = await screen.findByRole("region", { name: "Finish setup 1/4" });
    // KIN-185: the shared Meter (brand track and fill), with the count as its value text.
    const bar = within(banner).getByRole("progressbar", { name: "Finish setup 1/4" });
    expect(bar).toHaveAttribute("aria-valuetext", "1 of 4 steps done");
    expect(bar).toHaveClass("meter-track");
    expect(within(banner).getByRole("link", { name: "Continue setup" })).toHaveAttribute("href", "/setup");
    await expectAccessible(container);
    await userEvent.setup().click(within(banner).getByRole("button", { name: "Hide setup guide" }));
    await waitFor(() => expect(screen.queryByRole("region", { name: /Finish setup/ })).not.toBeInTheDocument());
    await expectStatus("Setup guide hidden.");
    expect(dismissed).toBe(true);
  });

  it("is hidden once every step is done", async () => {
    signedIn();
    installation({ projects: [project], github: true, repos: true, runners: [runner("box", "approved")] });
    server.use(
      http.get("/api/telegram/settings", () => json({ configured: true, botUsername: "kin_bot", appShortName: "app", tokenSet: true, updatedAt: null })),
      http.get("/api/telegram/link", () => json({ configured: true, identity: { telegramId: "1", username: "o", linkedAt: "2026-12-01T10:00:00Z" }, request: null })),
    );
    await renderApp("/");
    expect(await screen.findByRole("heading", { level: 1, name: "Overview" })).toBeInTheDocument();
    const status = await screen.findByRole("list", { name: "Integration status" }); // the installation was read
    expect(within(status).getByText("GitHub").closest("li")).toHaveTextContent("Connected");
    expect(screen.queryByRole("region", { name: /Finish setup/ })).not.toBeInTheDocument();
  });

  it("is never shown to members", async () => {
    signedIn({ ...owner, role: "user" });
    let asked = false;
    server.use(http.get("/api/setup/guide", () => ((asked = true), apiError(403, "forbidden"))));
    await renderApp("/");
    expect(await screen.findByRole("heading", { level: 1, name: "Overview" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: /Finish setup/ })).not.toBeInTheDocument();
    expect(asked).toBe(false);
  });
});
