import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { describe, expect, it } from "vitest";
import type { Project, ProjectRepository, RepositoryGitHub } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";

const at = "2026-12-14T10:00:00Z";
const alpha: Project = { id: "p1", slug: "alpha", name: "Alpha", myRole: "owner", createdAt: at };
const ok: RepositoryGitHub = { installed: true, defaultBranch: "main", protection: "protected", unprotected: [], sync: { status: "ok", requestedAt: null, checkedAt: at } };
const repo = (name: string, over: Partial<ProjectRepository> = {}): ProjectRepository => ({
  id: name, owner: "acme", name, fullName: `acme/${name}`, integrationBranch: "dev", testCommand: "", role: "", description: "", main: false,
  protectedBranches: ["main", "master"], createdAt: at, updatedAt: at, github: ok, ...over,
});

/** A project with these repositories; the App reaches `reachable`. */
function panel(repositories: ProjectRepository[], reachable: string[] = []) {
  const state = { repositories, puts: [] as Record<string, unknown>[], batch: [] as unknown[], answer: undefined as Response | undefined, syncs: [] as string[] };
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects/p1", () => json(alpha)),
    http.get("/api/projects/p1/integrations", () => json({ projectId: "p1", youtrackProject: "", youtrackLink: "", repositories: state.repositories })),
    http.get("/api/github/repositories", () => json({ repositories: reachable.map((fullName, id) => ({ id, fullName, private: true, archived: fullName.endsWith("-old"), syncedAt: at })) })),
    http.post("/api/projects/p1/repositories/batch", async ({ request }) => {
      const { repositories: rs } = (await request.json()) as { repositories: { owner: string; name: string }[] };
      state.batch.push(rs);
      if (state.answer) return state.answer;
      const added = rs.map((r) => repo(r.name));
      state.repositories = [...state.repositories, ...added];
      return json({ repositories: added }, 201);
    }),
    http.put("/api/projects/p1/repositories/:id", async ({ params, request }) => {
      const change = (await request.json()) as Partial<ProjectRepository>;
      state.puts.push({ id: params.id, ...change });
      if (state.answer) return state.answer;
      state.repositories = state.repositories.map((r) => (r.id === params.id ? { ...r, ...change } : change.main ? { ...r, main: false } : r));
      return json(state.repositories.find((r) => r.id === params.id));
    }),
    http.post("/api/projects/p1/repositories/:id/sync", ({ params }) => {
      state.syncs.push(String(params.id));
      return json(state.repositories.find((r) => r.id === params.id), 202);
    }),
  );
  return state;
}
const section = () => screen.findByRole("region", { name: "Repositories" });

describe("adding repositories (KIN-324)", () => {
  it("adds the ticked ones at once; one that is here already cannot be ticked", async () => {
    const state = panel([repo("api")], ["acme/api", "acme/site-old", "acme/web", "acme/worker"]);
    const { container } = await renderApp("/projects/p1/repositories");
    const user = userEvent.setup();
    await user.click(within(await section()).getByRole("button", { name: "Add repositories" }));
    const dialog = screen.getByRole("dialog", { name: "Add repositories" });
    expect(await within(dialog).findByRole("checkbox", { name: /acme\/api already in this project/ })).toBeDisabled();
    expect(within(dialog).queryByRole("checkbox", { name: /site-old/ })).not.toBeInTheDocument(); // archived
    await user.click(within(dialog).getByRole("button", { name: "Add repository" }));
    expect(within(dialog).getByRole("alert")).toHaveTextContent("Tick at least one repository.");
    await user.click(within(dialog).getByRole("checkbox", { name: "acme/web" }));
    await user.click(within(dialog).getByRole("checkbox", { name: "acme/worker" }));
    expect(within(dialog).getByText("2 chosen")).toBeInTheDocument();
    await expectAccessible(container);
    await user.click(within(dialog).getByRole("button", { name: "Add 2 repositories" }));
    await expectStatus("2 repositories added.");
    expect(state.batch).toEqual([[{ owner: "acme", name: "web", integrationBranch: "dev" }, { owner: "acme", name: "worker", integrationBranch: "dev" }]]);
    expect(await screen.findByRole("cell", { name: /^acme\/worker/ })).toBeInTheDocument();
  });

  it("counts what the search hides, and takes one typed by hand", async () => {
    const state = panel([], Array.from({ length: 12 }, (_, i) => `acme/part-${i}`));
    await renderApp("/projects/p1/repositories");
    const user = userEvent.setup();
    await user.click(within(await section()).getByRole("button", { name: "Add repositories" }));
    const dialog = screen.getByRole("dialog", { name: "Add repositories" });
    await user.click(await within(dialog).findByRole("checkbox", { name: "acme/part-3" }));
    await fill(user, within(dialog).getByRole("searchbox"), "part-7");
    expect(await within(dialog).findByText("1 chosen Hidden by the search: 1.")).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Enter the owner and the name instead" }));
    await user.click(within(dialog).getByRole("button", { name: "Add repository" }));
    expect(within(dialog).getByLabelText("Owner")).toHaveFocus();
    await fill(user, within(dialog).getByLabelText("Owner"), "acme");
    await fill(user, within(dialog).getByLabelText("Repository"), "hidden");
    await user.click(within(dialog).getByRole("button", { name: "Add repository" }));
    await expectStatus("acme/hidden added.");
    expect(state.batch).toEqual([[{ owner: "acme", name: "hidden", integrationBranch: "dev" }]]);
  });

  it("names the repository that stands in the way and keeps the choice", async () => {
    const state = panel([], ["acme/web", "acme/worker"]);
    state.answer = HttpResponse.json({ error: "repository_exists", message: "x", field: "repositories", repository: "acme/web" }, { status: 409 });
    await renderApp("/projects/p1/repositories");
    const user = userEvent.setup();
    await user.click(within(await section()).getByRole("button", { name: "Add repositories" }));
    const dialog = screen.getByRole("dialog", { name: "Add repositories" });
    await user.click(await within(dialog).findByRole("checkbox", { name: "acme/web" }));
    await user.click(within(dialog).getByRole("checkbox", { name: "acme/worker" }));
    await user.click(within(dialog).getByRole("button", { name: "Add 2 repositories" }));
    expect(await within(dialog).findByText(/acme\/web is registered already/)).toBeInTheDocument();
    expect(within(dialog).getByRole("checkbox", { name: "acme/worker" })).toBeChecked();
  });
});

describe("the list of repositories (KIN-324)", () => {
  const free: RepositoryGitHub = { ...ok, protection: "unprotected", unprotected: ["main"], noBranchRules: true };
  const twenty = Array.from({ length: 20 }, (_, i) => repo(`service-${i + 1}`, { role: i ? "service" : "frontend", description: `Part ${i + 1}`, github: free }));

  it("stays readable at twenty: one warning for all, a problem in view, a search by name, role and description", async () => {
    panel([...twenty.slice(0, 19), repo("service-20", { github: { ...ok, branchMissing: true } })]);
    const { container } = await renderApp("/projects/p1/repositories");
    const list = await section();
    expect(await within(list).findAllByRole("row")).toHaveLength(21);
    expect(within(list).getAllByText(/does not offer branch rules/)).toHaveLength(1);
    expect(within(list).getByText(/This concerns acme\/service-1, acme\/service-2, acme\/service-3 and 16 more\./)).toBeInTheDocument();
    expect(within(list).getByText(/^acme\/service-20 has no branch “dev” yet/)).toBeInTheDocument();
    expect(within(list).getAllByText("Ready")).toHaveLength(19); // told above, not on every row
    await expectAccessible(container);
    const user = userEvent.setup();
    await fill(user, within(list).getByRole("searchbox", { name: "Find a repository" }), "frontend");
    await waitFor(() => expect(within(list).getAllByRole("row")).toHaveLength(2));
  });

  it("edits role and description, and leaves GitHub's text alone when it was not touched", async () => {
    const state = panel([repo("api", { description: "From GitHub", descriptionFromGithub: true })]);
    await renderApp("/projects/p1/repositories");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Edit acme/api" }));
    let dialog = screen.getByRole("dialog", { name: "Edit acme/api" });
    expect(within(dialog).getByLabelText("Description")).toHaveAccessibleDescription(/Taken from GitHub/);
    await user.selectOptions(within(dialog).getByLabelText("Role"), "Backend");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await expectStatus("acme/api saved.");
    expect(state.puts[0]).toEqual({ id: "api", integrationBranch: "dev", testCommand: "", role: "backend" });
    await user.click(screen.getByRole("button", { name: "Edit acme/api" }));
    dialog = screen.getByRole("dialog", { name: "Edit acme/api" });
    await user.clear(within(dialog).getByLabelText("Description"));
    await fill(user, within(dialog).getByLabelText("Description"), "Orders\nand payments");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(state.puts[1]).toMatchObject({ description: "Orders and payments" }));
  });

  it("shows a refused field next to it", async () => {
    const state = panel([repo("api")]);
    state.answer = HttpResponse.json({ error: "validation", message: "repository_description", field: "description" }, { status: 422 });
    await renderApp("/projects/p1/repositories");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Edit acme/api" }));
    await fill(user, screen.getByLabelText("Description"), "x");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.getByLabelText("Description")).toHaveAccessibleDescription("Use one line of up to 500 characters."));
  });

  it("chooses the main repository; one repository needs none", async () => {
    const state = panel([repo("api"), repo("web")]);
    const { unmount } = await renderApp("/projects/p1/repositories");
    const user = userEvent.setup();
    expect(await screen.findByText(/No main repository is chosen/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "More actions: acme/web" }));
    await user.click(screen.getByRole("menuitem", { name: "Make it the main repository" }));
    await expectStatus("acme/web is now the main repository.");
    expect(state.puts).toEqual([{ id: "web", integrationBranch: "dev", main: true }]);
    await waitFor(() => expect(screen.queryByText(/No main repository is chosen/)).not.toBeInTheDocument());
    expect(within(screen.getByRole("cell", { name: /^acme\/web/ })).getByText("Main")).toBeInTheDocument();
    unmount();
    panel([repo("api")]);
    await renderApp("/projects/p1/repositories");
    await user.click(await screen.findByRole("button", { name: "More actions: acme/api" }));
    expect(screen.queryByRole("menuitem", { name: /main repository/ })).not.toBeInTheDocument();
    expect(screen.queryByText(/No main repository is chosen/)).not.toBeInTheDocument();
  });

  it("goes on refreshing after a failure and names it", async () => {
    const state = panel([repo("api"), repo("web")]);
    server.use(http.post("/api/projects/p1/repositories/api/sync", () => HttpResponse.json({ error: "internal", message: "x" }, { status: 500 })));
    await renderApp("/projects/p1/repositories");
    await userEvent.click(await screen.findByRole("button", { name: "Refresh all from GitHub" }));
    expect(await screen.findByText(/^acme\/api: /)).toBeInTheDocument();
    expect(state.syncs).toEqual(["web"]);
  });

  it("refreshes all of them, in Russian too", async () => {
    const state = panel([repo("api"), repo("web", { role: "frontend" })]);
    await renderApp("/projects/p1/repositories", "ru");
    expect(await screen.findByText("Фронтенд")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Обновить все из GitHub" }));
    await waitFor(() => expect(state.syncs).toEqual(["api", "web"]));
  });
});
