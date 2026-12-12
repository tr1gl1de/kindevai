import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { AutonomySetting, AutonomySwitches, Me, Project, ProjectAutonomy } from "../../../api/types";
import { HttpResponse } from "msw";
import { apiError, json, owner, server } from "../../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../../test/render";

const off: AutonomySwitches = { start: false, merge: false, mergeWithoutCi: false, releasePr: false };
const ask: AutonomySetting = { ...off, preset: "ask", setBy: "", setAt: null };
const dev: AutonomySetting = { start: true, merge: true, mergeWithoutCi: false, releasePr: false, preset: "dev", setBy: "owner", setAt: "2026-12-12T10:00:00Z" };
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

describe("agent autonomy of a project", () => {
  it("shows today's behaviour by default and says in a sentence what a choice means", async () => {
    setup(base);
    const user = userEvent.setup();
    const { container } = await renderApp("/projects/p1/autonomy");
    expect(await screen.findByRole("radio", { name: "Ask me at every step" })).toBeChecked();
    expect(screen.getByText(/waits again before the merge into dev/)).toBeInTheDocument();
    expect(screen.queryByRole("checkbox", { name: /no CI/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Repositories" })).not.toBeInTheDocument(); // one repository: one setting
    await user.click(screen.getByRole("radio", { name: "Work alone up to dev" }));
    expect(screen.getByText(/You merge into main/)).toBeInTheDocument();
    await user.click(screen.getByRole("radio", { name: "Work alone and open a pull request into main" }));
    expect(screen.getByText(/opens a pull request from dev into main; you merge into main/)).toBeInTheDocument();
    await user.click(screen.getByRole("radio", { name: "My own combination" }));
    await user.click(screen.getByRole("checkbox", { name: "Start without my approval of the plan" }));
    expect(screen.getByText(/asks you before the merge into dev/)).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("warns before outsiders' text can reach dev, then asks for a confirmation and saves", async () => {
    const puts = setup({ ...base, exposures: [{ code: "public_repository", repositories: ["acme/web"] }, { code: "external_tracker", repositories: [] }] });
    const user = userEvent.setup();
    await renderApp("/projects/p1/autonomy");
    await user.click(await screen.findByRole("radio", { name: "Work alone up to dev" }));
    await user.click(screen.getByRole("button", { name: "Save autonomy" }));
    const warning = await screen.findByRole("alertdialog");
    expect(warning).toHaveTextContent(/anyone can write there \(acme\/web\)/);
    expect(warning).toHaveTextContent(/YouTrack/);
    expect(puts).toEqual([]); // nothing is sent before the warning is confirmed
    await user.click(within(warning).getByRole("button", { name: "I understand, turn it on" }));
    await confirmWithPassword(user);
    await expectStatus(/Agent autonomy saved/);
    expect(puts.at(-1)).toEqual({
      project: { start: true, merge: true, mergeWithoutCi: false, releasePr: false },
      repositories: {},
      acknowledged: ["public_repository", "external_tracker"],
    });
  });

  it("lets a repository differ, and needs no warning to tighten", async () => {
    const puts = setup({ ...base, project: dev, exposures: [{ code: "public_repository", repositories: ["acme/web"] }],
      repositories: [{ repository: "acme/web", own: null, inForce: dev }, { repository: "acme/api", own: null, inForce: dev }] });
    const user = userEvent.setup();
    await renderApp("/projects/p1/autonomy");
    await user.selectOptions(await screen.findByLabelText("acme/web: autonomy"), "Ask me at every step");
    await user.click(screen.getByRole("button", { name: "Save autonomy" }));
    await confirmWithPassword(user);
    await waitFor(() => expect(puts).toHaveLength(2));
    expect(puts.at(-1)).toEqual({ project: { start: true, merge: true, mergeWithoutCi: false, releasePr: false }, repositories: { "acme/web": off }, acknowledged: [] });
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
    expect(await screen.findByRole("radio", { name: "Work alone up to dev" })).toBeDisabled();
    expect(screen.getByText("Only the Owner can change this.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Save autonomy|Pause now/ })).not.toBeInTheDocument();
  });

  it("reads naturally in Russian", async () => {
    setup(base);
    await renderApp("/projects/p1/autonomy", "ru");
    expect(await screen.findByRole("radio", { name: "Спрашивать меня на каждом шаге" })).toBeChecked();
    expect(screen.getByRole("heading", { name: "Самостоятельность агента" })).toBeInTheDocument();
  });

  it("keeps the choice and explains a failure", async () => {
    setup(base);
    server.use(http.put("/api/projects/p1/autonomy", () => apiError(500, "internal")));
    const user = userEvent.setup();
    await renderApp("/projects/p1/autonomy");
    await user.click(await screen.findByRole("radio", { name: "Work alone up to dev" }));
    await user.click(screen.getByRole("button", { name: "Save autonomy" }));
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: "Work alone up to dev" })).toBeChecked();
  });
});
