import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { AutonomySetting, AutonomySwitches, Me, Project, ProjectAutonomy } from "../../api/types";
import { HttpResponse } from "msw";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";

const off: AutonomySwitches = { start: false, merge: false, requireCi: false, releasePr: false, bypassPermissions: false, autoDecide: false };
const review: AutonomySwitches = { ...off, start: true };
const ask: AutonomySetting = { ...off, preset: "ask", level: "review", setBy: "", setAt: null };
const dev: AutonomySetting = { start: true, merge: true, requireCi: false, releasePr: false, preset: "dev", level: "custom", setBy: "owner", setAt: "2026-12-12T10:00:00Z" };
const project: Project = { id: "p1", slug: "web", name: "Web", createdAt: "2026-11-24T10:00:00Z", myRole: "owner" } as Project;
const repo = (repository: string, own: AutonomySetting | null = null) => ({ repository, own, inForce: own ?? ask });
const base: ProjectAutonomy = { project: ask, repositories: [repo("acme/web")], pause: null, exposures: [], canEdit: true };

function setup(a: ProjectAutonomy, me: Me = owner) {
  const puts: unknown[] = [];
  let confirmed = false;
  const stepUp = () =>
    HttpResponse.json({ error: "step_up_required", message: "x", scope: "autonomy:p1", methods: ["password"] }, { status: 403 });
  server.use(
    http.get("/api/auth/me", () => json(me)),
    http.get("/api/projects", () => json([project])),
    http.get("/api/projects/p1", () => json({ ...project, myRole: me.role === "owner" ? "owner" : "project_admin" })),
    http.get("/api/projects/p1/autonomy", () => json(a)),
    http.put("/api/projects/p1/autonomy", async ({ request }) => {
      const b = (await request.json()) as { project: AutonomySwitches };
      puts.push(b);
      return confirmed ? json({ ...a, project: { ...dev, ...b.project } }) : stepUp();
    }),
    http.put("/api/projects/p1/autonomy/pause", async ({ request }) => {
      const b = (await request.json()) as { paused: boolean };
      puts.push(b);
      if (!b.paused && !confirmed) return stepUp();
      return json({ ...a, pause: b.paused ? { by: "owner", at: "2026-12-12T10:00:00Z" } : null });
    }),
    http.post("/api/auth/step-up", () => {
      confirmed = true;
      return json({ status: "granted", scope: "autonomy:p1", method: "password" });
    }),
  );
  return puts;
}

async function confirmWithPassword(user: ReturnType<typeof userEvent.setup>) {
  const dialog = await screen.findByRole("alertdialog", { name: /confirm/i });
  await fill(user, within(dialog).getByLabelText(/password/i), "correct horse battery");
  await user.keyboard("{Enter}");
}

/** Opens the form: the project's, or a repository's. */
async function change(user: ReturnType<typeof userEvent.setup>, repository?: string) {
  await user.click(await screen.findByRole("button", { name: repository ? `Change autonomy of ${repository}` : "Change" }));
  return screen.findByRole("dialog");
}

describe("agent autonomy of a project", () => {
  it("says what the agent does without asking, when it asks and what it never does (KIN-315)", async () => {
    setup(base);
    const { container } = await renderApp("/projects/p1/autonomy");
    const now = await screen.findByRole("region", { name: "With review" });
    const steps = (name: string, within_: HTMLElement = now) => within(within(within_).getByRole("list", { name })).getAllByRole("listitem").map((x) => x.textContent);
    // start=false, merge=false: the agent starts on its own and merges nothing by itself.
    expect(steps("Without asking you the agent")).toEqual(["starts work as soon as a plan is ready"]);
    expect(steps("It stops and asks you")).toEqual(["before every merge into dev: it merges nothing by itself"]);
    expect(steps("It never")).toEqual(["merges or pushes into main or master: that is yours alone"]);
    expect(screen.queryByRole("radio")).not.toBeInTheDocument(); // the form opens from its button
    expect(screen.queryByRole("heading", { name: "Repositories" })).not.toBeInTheDocument(); // one repository: one setting

    const user = userEvent.setup();
    const form = await change(user);
    expect(within(form).getByRole("radio", { name: "With review" })).toBeChecked();
    expect(within(form).queryByRole("checkbox", { name: /no CI/ })).not.toBeInTheDocument();
    await user.click(within(form).getByRole("radio", { name: "Full" }));
    expect(steps("Without asking you the agent", form)[0]).toBe("starts work as soon as a plan is ready");
    // Full: the switched-on categories of the risk policy, and a plan the agent rated risky, still wait.
    expect(steps("It stops and asks you", form)).toEqual([expect.stringMatching(/category switched on in the risk policy, or a plan the agent itself rated as risky/)]);
    expect(steps("Without asking you the agent", form).join(" ")).toMatch(/merges into dev once CI has passed/);
    expect(steps("It never", form)).toHaveLength(1);
    expect(steps("Without asking you the agent", form).at(-1)).toMatch(/opens a pull request from dev into main, which waits for you/);
    await user.click(within(form).getByRole("radio", { name: "With review" }));
    expect(steps("It stops and asks you", form)).toEqual(["before every merge into dev: it merges nothing by itself"]);
    await expectAccessible(container);
  });

  it.each([
    ["unprotected", /No protection on GitHub: acme\/web/],
    ["unknown", /Not known yet whether they are protected: acme\/web/],
  ] as const)("warns that the runner's token could reach main while its protection is %s", async (protection, state) => {
    setup(base);
    server.use(http.get("/api/projects/p1/integrations", () => json({ projectId: "p1", youtrackProject: "", repositories: [{ id: "r1", fullName: "acme/web", github: { protection, sync: { status: "ok" } } }] })));
    await renderApp("/projects/p1/autonomy");
    const card = await screen.findByRole("region", { name: "Protect main and master on GitHub" });
    expect(card).toHaveClass("warn");
    expect(card).toHaveTextContent(/machine's access token the whole repository.*could push there too.*ruleset/);
    expect(card).toHaveTextContent(state);
    expect(within(card).getByRole("link", { name: "How to add the rule" })).toHaveAttribute("href", expect.stringMatching(/installation\/#protect-main$/));
  });

  it("does not ask for a rule that the GitHub plan does not have", async () => {
    setup(base);
    server.use(http.get("/api/projects/p1/integrations", () => json({ projectId: "p1", youtrackProject: "", repositories: [{ id: "r1", fullName: "acme/web", github: { protection: "unprotected", unprotected: ["main"], noBranchRules: true, sync: { status: "ok" } } }] })));
    await renderApp("/projects/p1/autonomy");
    const card = await screen.findByRole("region", { name: "main and master are not protected on GitHub" });
    expect(card).toHaveClass("warn");
    expect(card).toHaveTextContent(/does not offer branch rules for private repositories on your plan: acme\/web\..*paid GitHub plan, make the repository public, or accept the risk/);
    expect(within(card).queryByRole("link", { name: "How to add the rule" })).not.toBeInTheDocument();
  });

  it("keeps loading while a failed request is tried again, then says what failed", async () => {
    setup(base);
    let calls = 0;
    let fail = () => {};
    const again = new Promise<void>((r) => (fail = r));
    server.use(
      http.get("/api/projects/p1/autonomy", async () => {
        if (++calls > 1) await again;
        return apiError(500, "internal");
      }),
    );
    const { client } = await renderApp("/projects/p1/members");
    client.setDefaultOptions({ queries: { ...client.getDefaultOptions().queries, retry: 1, retryDelay: 0 } });
    await userEvent.setup().click(await screen.findByRole("tab", { name: "Autonomy" }));
    await waitFor(() => expect(calls).toBe(2));
    const section = await screen.findByRole("region", { name: "Agent autonomy" });
    expect(within(section).queryByRole("button", { name: "Try again" })).not.toBeInTheDocument();
    fail();
    expect(await within(section).findByRole("button", { name: "Try again" })).toBeInTheDocument();
  });

  it("is calm about main once GitHub protects it in every repository", async () => {
    setup(base);
    server.use(http.get("/api/projects/p1/integrations", () => json({ projectId: "p1", youtrackProject: "", repositories: [{ id: "r1", fullName: "acme/web", github: { protection: "protected", sync: { status: "ok" } } }] })));
    await renderApp("/projects/p1/autonomy");
    expect(await screen.findByRole("region", { name: "main and master are protected on GitHub" })).not.toHaveClass("warn");
  });

  it("warns before outsiders' text can reach dev, then asks for a confirmation and saves", async () => {
    const puts = setup({ ...base, exposures: [{ code: "public_repository", repositories: ["acme/web"] }, { code: "external_tracker", repositories: [] }] });
    const user = userEvent.setup();
    await renderApp("/projects/p1/autonomy");
    await change(user);
    await user.click(screen.getByRole("radio", { name: "Full" }));
    await user.click(screen.getByRole("button", { name: "Save autonomy" }));
    const warning = await screen.findByRole("alertdialog");
    expect(warning).toHaveTextContent(/anyone can write there \(acme\/web\)/);
    expect(warning).toHaveTextContent(/YouTrack/);
    expect(puts).toEqual([]); // nothing is sent before the warning is confirmed
    await user.click(within(warning).getByRole("button", { name: "I understand, turn it on" }));
    await confirmWithPassword(user);
    await expectStatus(/Agent autonomy saved/);
    expect(puts.at(-1)).toEqual({
      project: { start: true, merge: true, requireCi: false, releasePr: true, bypassPermissions: false, autoDecide: false },
      repositories: {},
      acknowledged: ["public_repository", "external_tracker"],
    });
    // Three dialogs, one on another, are gone: the focus is back on the button that opened the first.
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    await waitFor(() => expect(screen.getByRole("button", { name: "Change" })).toHaveFocus());
  });

  it("says that a repository without CI checks is merged by default, and that requiring CI stops it (KIN-436)", async () => {
    setup({ ...base, project: { ...ask, requireCi: true } });
    await renderApp("/projects/p1/autonomy");
    const now = await screen.findByRole("region", { name: "With review" });
    expect(within(now).getByRole("list", { name: "Without asking you the agent" })).not.toHaveTextContent(/no CI|without waiting/);
    expect(within(now).getByText("CI is required: a repository without CI checks is never merged, the task waits for you.")).toBeInTheDocument();
  });

  it("offers \"Require CI\" in every mode and needs the warnings confirmed to lift it (KIN-436)", async () => {
    const puts = setup({ ...base, project: { ...ask, requireCi: true }, exposures: [{ code: "public_repository", repositories: ["acme/web"] }] });
    const user = userEvent.setup();
    await renderApp("/projects/p1/autonomy");
    await change(user);
    const box = screen.getByRole("checkbox", { name: "Require CI" });
    expect(box).toBeChecked();
    await user.click(box);
    expect(screen.getByText(/merge waits 3 minutes for one to appear/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Save autonomy" }));
    const warning = await screen.findByRole("alertdialog");
    await user.click(within(warning).getByRole("button", { name: "I understand, turn it on" }));
    await confirmWithPassword(user);
    await expectStatus(/Agent autonomy saved/);
    expect(puts.at(-1)).toEqual({ project: review, repositories: {}, acknowledged: ["public_repository"] });
  });

  it("lets a repository differ, and needs no warning to tighten", async () => {
    const puts = setup({ ...base, project: dev, exposures: [{ code: "public_repository", repositories: ["acme/web"] }],
      repositories: [{ repository: "acme/web", own: null, inForce: dev }, { repository: "acme/api", own: null, inForce: dev }] });
    const user = userEvent.setup();
    await renderApp("/projects/p1/autonomy");
    const form = await change(user, "acme/web");
    expect(within(form).getByRole("radio", { name: "Same as the project" })).toBeChecked();
    await user.click(within(form).getByRole("radio", { name: "With review" }));
    await user.click(screen.getByRole("button", { name: "Save autonomy" }));
    await confirmWithPassword(user);
    await waitFor(() => expect(puts).toHaveLength(2));
    expect(puts.at(-1)).toEqual({ project: { start: true, merge: true, requireCi: false, releasePr: false, bypassPermissions: false, autoDecide: false }, repositories: { "acme/web": review }, acknowledged: [] });
  });

  it("sends a repository's own setting back unchanged when the project changes, and lets it follow the project again", async () => {
    const own: AutonomySetting = { ...off, merge: true, preset: "custom", level: "custom", setBy: "owner", setAt: null };
    const puts = setup({ ...base, project: dev, repositories: [{ repository: "acme/web", own, inForce: own }] });
    const user = userEvent.setup();
    await renderApp("/projects/p1/autonomy");
    const form = await change(user);
    await user.click(within(form).getByRole("radio", { name: "With review" }));
    await user.click(within(form).getByRole("button", { name: "Save autonomy" }));
    await confirmWithPassword(user);
    await waitFor(() => expect(puts).toHaveLength(2));
    expect(puts.at(-1)).toEqual({ project: review, repositories: { "acme/web": { ...off, merge: true } }, acknowledged: [] });

    const repository = await change(user, "acme/web");
    await user.click(within(repository).getByRole("radio", { name: "Same as the project" }));
    await user.click(within(repository).getByRole("button", { name: "Save autonomy" }));
    await waitFor(() => expect(puts).toHaveLength(3));
    expect(puts.at(-1)).toMatchObject({ repositories: {} });
  });

  it("pauses at once and confirms before it resumes", async () => {
    const puts = setup({ ...base, project: dev });
    const user = userEvent.setup();
    await renderApp("/projects/p1/autonomy");
    await user.click(await screen.findByRole("button", { name: "Pause now" }));
    await expectStatus("Automatic work is paused.");
    expect(screen.getByText(/nothing starts or merges by itself/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Resume" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Resume" }));
    await confirmWithPassword(user);
    await expectStatus("Automatic work resumed.");
    expect(puts).toEqual([{ paused: true }, { paused: false }, { paused: false }]);
  });

  it("is read-only for a project admin", async () => {
    setup({ ...base, project: dev, canEdit: false }, { id: "u2", login: "alice", role: "user", mustChangePassword: false });
    await renderApp("/projects/p1/autonomy");
    expect(await screen.findByRole("region", { name: "Full (no release pull request)" })).toBeInTheDocument();
    // The state of each repository is the Owner's to read; the warning itself is for everyone here.
    expect(screen.getByRole("region", { name: "Protect main and master on GitHub" })).toBeInTheDocument();
    expect(screen.getByText("Only the Owner can change this.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Change|Pause now/ })).not.toBeInTheDocument();
  });

  it("reads naturally in Russian", async () => {
    setup(base);
    await renderApp("/projects/p1/autonomy", "ru");
    expect(await screen.findByRole("region", { name: "С ревью" })).toHaveTextContent(/Остановится и спросит вас/);
    expect(screen.getByRole("heading", { name: "Самостоятельность агента" })).toBeInTheDocument();
  });

  it("says in Russian that the agent starts on its own and merges nothing with review (KIN-570)", async () => {
    setup(base);
    await renderApp("/projects/p1/autonomy", "ru");
    const now = await screen.findByRole("region", { name: "С ревью" });
    expect(within(now).getByRole("list", { name: "Не спрашивая вас, агент" })).toHaveTextContent("начинает работу, как только готов план");
    expect(within(now).getByRole("list", { name: "Остановится и спросит вас" })).toHaveTextContent("перед каждым слиянием в dev: сам он ничего не сливает");
    expect(document.body.textContent).not.toMatch(/Полная автономность|песочница и проверки сети действуют всегда/);
  });

  it("does not promise the optional sandbox or network checks (KIN-570)", async () => {
    setup(base);
    await renderApp("/projects/p1/autonomy");
    await screen.findByRole("region", { name: "With review" });
    expect(document.body.textContent).not.toMatch(/sandbox|network checks/i);
    expect(document.body.textContent).toMatch(/independent review and the limits on fix rounds stay on/);
    expect(document.body.textContent).toMatch(/Files changed outside the plan's list are shown to you.*do not stop the agent/);
  });

  it("folds CI, the CLI mode and the agent's decisions under Additional, which tells what differs from the defaults (KIN-570)", async () => {
    setup({ ...base, project: { ...ask, start: true, requireCi: true, autoDecide: true, bypassPermissions: true } });
    const user = userEvent.setup();
    await renderApp("/projects/p1/autonomy");
    const form = await change(user);
    const summary = within(form).getByText("Additional").closest("summary")!;
    const fold = summary.closest("details")!;
    expect(fold).not.toHaveAttribute("open");
    expect(fold).toContainElement(within(form).getByRole("checkbox", { name: "Require CI" }));
    expect(fold).toContainElement(within(form).getByRole("checkbox", { name: "No permission prompts" }));
    expect(fold).toContainElement(within(form).getByRole("radiogroup", { name: "When the agent asks you to decide" }));
    expect(summary).toHaveTextContent("CI required");
    expect(summary).toHaveTextContent("no permission prompts");
    expect(summary).toHaveTextContent("takes the advised option");
    await user.click(summary);
    await user.click(within(form).getByRole("checkbox", { name: "Require CI" }));
    expect(summary).not.toHaveTextContent("CI required");
  });

  it("says nothing extra in the fold's title while everything is at its default (KIN-570)", async () => {
    setup(base);
    const user = userEvent.setup();
    await renderApp("/projects/p1/autonomy");
    const form = await change(user);
    expect(within(form).getByText("Additional").closest("summary")!.textContent).toBe("Additional");
  });

  it("keeps the choice and explains a failure", async () => {
    setup(base);
    server.use(http.put("/api/projects/p1/autonomy", () => apiError(500, "internal")));
    const user = userEvent.setup();
    await renderApp("/projects/p1/autonomy");
    await change(user);
    await user.click(screen.getByRole("radio", { name: "Full" }));
    await user.click(screen.getByRole("button", { name: "Save autonomy" }));
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: "Full" })).toBeChecked();
  });

  it("offers exactly two levels with a one-line explanation each (KIN-511)", async () => {
    setup(base);
    const user = userEvent.setup();
    await renderApp("/projects/p1/autonomy");
    const form = await change(user);
    expect(within(form).getAllByRole("radio").map((r) => r.getAttribute("value"))).toEqual(expect.arrayContaining(["review", "full"]));
    const levels = within(form).getByRole("radiogroup", { name: "Agent autonomy" });
    expect(within(levels).getAllByRole("radio")).toHaveLength(2);
    expect(levels).toHaveTextContent("The agent plans, writes the code and opens a pull request into dev. You review and merge it.");
    expect(levels).toHaveTextContent("The agent also merges into dev and keeps a pull request into main open. Only you merge main.");
    expect(form.textContent).not.toMatch(/Ask me at every step|Work alone|own combination/);
    // Arrow keys move between the two, each is reachable by its label.
    await user.click(within(form).getByRole("radio", { name: "With review" }));
    await user.keyboard("{ArrowDown}");
    await waitFor(() => expect(within(form).getByRole("radio", { name: "Full" })).toHaveFocus());
  });

  it("shows a legacy start+merge value as Full without a release PR and saves it as a level (KIN-511)", async () => {
    const puts = setup({ ...base, project: dev, repositories: [repo("acme/web", null)] });
    const user = userEvent.setup();
    await renderApp("/projects/p1/autonomy");
    expect(await screen.findByRole("region", { name: "Full (no release pull request)" })).toBeInTheDocument();
    const form = await change(user);
    expect(within(form).getByRole("radio", { name: "Full (no release pull request)" })).toBeChecked();
    await user.click(within(form).getByRole("radio", { name: "Full" }));
    expect(within(form).getByRole("radio", { name: "Full" })).toBeChecked();
    await user.click(within(form).getByRole("button", { name: "Save autonomy" }));
    await confirmWithPassword(user);
    await waitFor(() => expect(puts).toHaveLength(2));
    expect(puts.at(-1)).toMatchObject({ project: { start: true, merge: true, releasePr: true } });
  });

  it("returns a repository to its own legacy steps, not the project's (KIN-511)", async () => {
    const own: AutonomySetting = { ...off, merge: true, preset: "custom", level: "custom", setBy: "owner", setAt: null };
    const puts = setup({ ...base, project: { ...ask, start: true }, repositories: [{ repository: "acme/web", own, inForce: own }] });
    const user = userEvent.setup();
    await renderApp("/projects/p1/autonomy");
    const form = await change(user, "acme/web");
    await user.click(within(form).getByRole("radio", { name: "Full" }));
    await user.click(within(form).getByRole("radio", { name: "Custom" }));
    await user.click(within(form).getByRole("radio", { name: "Same as the project" }));
    await user.click(within(form).getByRole("radio", { name: "Custom" }));
    await user.click(within(form).getByRole("button", { name: "Save autonomy" }));
    await waitFor(() => expect(puts.length).toBeGreaterThan(0));
    expect(puts.at(-1)).toMatchObject({ repositories: { "acme/web": { start: false, merge: true, releasePr: false } } });
  });
});
