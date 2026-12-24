import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { describe, expect, it } from "vitest";
import type { Project, ProjectIntegrations, YouTrackProject, YouTrackProjects } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";

const at = "2026-12-14T10:00:00Z";
const alpha: Project = { id: "p1", slug: "alpha", name: "Alpha", myRole: "owner", createdAt: at };
const shop: YouTrackProject = { shortName: "SHOP", name: "Online shop", archived: false, linkedTo: null };
const ops: YouTrackProject = { shortName: "OPS", name: "Operations", archived: false, linkedTo: { id: "p2", name: "Beta" } };
const old: YouTrackProject = { shortName: "OLD", name: "Old site", archived: true, linkedTo: null };

/** A panel whose YouTrack has these projects; `state` changes as the server's would. */
function panel(projects: YouTrackProject[], over: Partial<YouTrackProjects> = {}, link: Partial<ProjectIntegrations> = {}) {
  const state = {
    list: { total: projects.length, truncated: false, readAt: at, check: { status: "ok", requestedAt: null, checkedAt: at }, ...over } as Omit<YouTrackProjects, "projects">,
    link: { projectId: "p1", youtrackProject: "", youtrackLink: "", repositories: [], ...link } as ProjectIntegrations,
    refreshed: 0,
    put: [] as string[],
    answer: undefined as Response | undefined,
  };
  const view = (query = "") => {
    const found = projects.filter((p) => `${p.name} ${p.shortName}`.toLowerCase().includes(query.toLowerCase()));
    return { ...state.list, projects: state.list.readAt ? found : [], total: query ? found.length : state.list.total };
  };
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects/p1", () => json(alpha)),
    http.get("/api/projects/p1/youtrack", () => json({ connected: true, binding: null, status: "ok", lastPolledAt: null, recent: [] })),
    http.get("/api/projects/p1/integrations", () => json(state.link)),
    http.get("/api/integrations/youtrack/projects", ({ request }) => json(view(new URL(request.url).searchParams.get("query") ?? ""))),
    http.post("/api/integrations/youtrack/projects/refresh", () => {
      state.refreshed++;
      return json(view(), 202);
    }),
    http.put("/api/projects/p1/integrations/youtrack", async ({ request }) => {
      const { shortName } = (await request.json()) as { shortName: string };
      state.put.push(shortName);
      if (state.answer) return state.answer;
      state.link = { ...state.link, youtrackProject: shortName, youtrackLink: shortName ? "found" : "" };
      return json(state.link);
    }),
  );
  return state;
}

async function openForm() {
  const user = userEvent.setup();
  const page = await renderApp("/projects/p1/tracker");
  await user.click(await screen.findByRole("button", { name: /^(Change the|Choose a) YouTrack project$/ }));
  return { user, dialog: screen.getByRole("dialog", { name: "Link to YouTrack" }), ...page };
}

describe("choosing a YouTrack project (KIN-322)", () => {
  it("links a project from the list; one used elsewhere says where and cannot be chosen", async () => {
    const state = panel([shop, ops, old]);
    const { user, dialog, container } = await openForm();
    const choice = await within(dialog).findByRole("radio", { name: /Online shop.*SHOP/ });
    expect(state.refreshed).toBe(1); // read again when the form opens
    expect(within(dialog).getByRole("radio", { name: /Operations.*already linked to Beta/ })).toBeDisabled();
    expect(within(dialog).getByRole("radio", { name: /Old site.*archived/ })).toBeEnabled();
    expect(within(dialog).queryByRole("searchbox")).not.toBeInTheDocument(); // a short list needs none
    await expectAccessible(container);
    await user.click(within(dialog).getByRole("button", { name: "Save YouTrack project" }));
    expect(within(dialog).getByRole("radiogroup", { name: "YouTrack project" })).toHaveAccessibleDescription(/required|enter|fill/i);
    // The group hands the focus to its first option that can be chosen (KIN-434, Radix radio group).
    expect(within(dialog).getByRole("radiogroup", { name: "YouTrack project" })).toContainElement(document.activeElement as HTMLElement);
    expect(document.activeElement).toHaveRole("radio");
    expect(state.put).toEqual([]);
    await user.click(choice);
    await user.click(within(dialog).getByRole("button", { name: "Save YouTrack project" }));
    await expectStatus("Alpha is linked to YouTrack project SHOP.");
    expect(state.put).toEqual(["SHOP"]);
  });

  it("searches a long list, and Enter in the search does not save", async () => {
    const many = Array.from({ length: 30 }, (_, i): YouTrackProject => ({ shortName: `P${i}`, name: `Project ${i}`, archived: false, linkedTo: null }));
    const state = panel([...many, shop]);
    const { user, dialog } = await openForm();
    await user.type(await within(dialog).findByRole("searchbox", { name: "Find a project" }), "shop{Enter}");
    await waitFor(() => expect(within(within(dialog).getByRole("radiogroup", { name: "YouTrack project" })).getAllByRole("radio")).toHaveLength(1));
    expect(state.put).toEqual([]);
    await user.click(within(dialog).getByRole("radio", { name: /Online shop/ }));
    await user.clear(within(dialog).getByRole("searchbox"));
    await fill(user, within(dialog).getByRole("searchbox"), "nothing like it");
    expect(await within(dialog).findByText("Nothing found for “nothing like it”.")).toBeInTheDocument();
    expect(within(dialog).getByRole("radio", { name: /SHOP/ })).toBeChecked(); // the choice stays in view
  });

  it("unlinks with a choice of its own", async () => {
    const state = panel([shop], {}, { youtrackProject: "SHOP", youtrackLink: "found" });
    const { user, dialog } = await openForm();
    await user.click(await within(dialog).findByRole("radio", { name: "Not linked" }));
    await user.click(within(dialog).getByRole("button", { name: "Save YouTrack project" }));
    await expectStatus("Alpha is no longer linked to YouTrack.");
    expect(state.put).toEqual([""]);
  });

  it("takes a typed short name and explains a typo at the field", async () => {
    const state = panel([shop]);
    state.answer = HttpResponse.json({ error: "youtrack_project_unknown", message: "x", field: "shortName" }, { status: 422 });
    const { user, dialog } = await openForm();
    await user.click(await within(dialog).findByRole("button", { name: "Enter the short name instead" }));
    const field = within(dialog).getByLabelText("Short name in YouTrack");
    await fill(user, field, "shpo");
    await user.click(within(dialog).getByRole("button", { name: "Save YouTrack project" }));
    await waitFor(() => expect(field).toHaveAccessibleDescription(/YouTrack has no project SHPO/));
    expect(field).toHaveFocus();
    state.answer = HttpResponse.json({ error: "youtrack_projects_pending", message: "x", field: "shortName" }, { status: 409 });
    await user.click(within(dialog).getByRole("button", { name: "Save YouTrack project" }));
    await waitFor(() => expect(field).toHaveAccessibleDescription(/still being read/));
  });

  it("falls back to typing while YouTrack does not answer, and says the name was not checked", async () => {
    const state = panel([], { readAt: null, check: { status: "failed", code: "unreachable", detail: "timeout", requestedAt: null, checkedAt: at } });
    state.answer = json({ ...state.link, youtrackProject: "SHOP", youtrackLink: "unverified" });
    const { user, dialog } = await openForm();
    expect(await within(dialog).findByText(/Kindevai could not open this address.*\(timeout\)/)).toBeInTheDocument();
    await fill(user, within(dialog).getByLabelText("Short name in YouTrack"), "SHOP");
    await user.click(within(dialog).getByRole("button", { name: "Save YouTrack project" }));
    await expectStatus("Alpha is linked to SHOP. YouTrack did not confirm that this project exists.");
  });

  it("saves a typed name while YouTrack is not connected", async () => {
    const state = panel([]);
    server.use(
      http.get("/api/integrations/youtrack/projects", () => apiError(409, "not_configured")),
      http.post("/api/integrations/youtrack/projects/refresh", () => apiError(409, "not_configured")),
    );
    state.answer = json({ ...state.link, youtrackProject: "SHOP", youtrackLink: "unverified" });
    const { user, dialog } = await openForm();
    expect(await within(dialog).findByText(/YouTrack is not connected yet/)).toBeInTheDocument();
    await fill(user, within(dialog).getByLabelText("Short name in YouTrack"), "SHOP");
    await user.click(within(dialog).getByRole("button", { name: "Save YouTrack project" }));
    await expectStatus("Alpha is linked to SHOP. YouTrack did not confirm that this project exists.");
  });

  it("waits for the first reading, then shows the projects", async () => {
    const state = panel([shop], { readAt: null, check: { status: "pending", requestedAt: at, checkedAt: null } });
    const { dialog } = await openForm();
    expect(await within(dialog).findByText("Reading the projects from YouTrack…")).toBeInTheDocument();
    expect(within(dialog).queryByRole("radiogroup", { name: "YouTrack project" })).not.toBeInTheDocument();
    expect(within(dialog).queryByRole("textbox")).not.toBeInTheDocument(); // not a reason to type yet
    state.list = { ...state.list, readAt: at, check: { status: "ok", requestedAt: null, checkedAt: at } };
    expect(await within(dialog).findByRole("radio", { name: /Online shop/ })).toBeInTheDocument();
  });

  it("keeps the older list when a new reading fails, and finds what was typed in it", async () => {
    panel([shop], { check: { status: "failed", code: "unauthorized", requestedAt: null, checkedAt: at } });
    const { user, dialog } = await openForm();
    expect(await within(dialog).findByText(/YouTrack rejected the token/)).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Enter the short name instead" }));
    await fill(user, within(dialog).getByLabelText("Short name in YouTrack"), "shop");
    await user.click(within(dialog).getByRole("button", { name: "Choose from the list" }));
    expect(within(within(dialog).getByRole("radiogroup", { name: "YouTrack project" })).getAllByRole("radio")).toHaveLength(1);
    expect(within(dialog).getByRole("radio", { name: /Online shop/ })).toBeChecked();
  });

  // KIN-380: the panel may show more than a member sees in YouTrack, so the Owner reads it before choosing the project.
  it("asks who sees the issues first and sends the answer", async () => {
    panel([shop]);
    const sent: unknown[] = [];
    server.use(http.put("/api/projects/p1/integrations/youtrack", async ({ request }) => {
      sent.push(await request.json());
      return json({ projectId: "p1", youtrackProject: "SHOP", youtrackLink: "found", boardAccess: "owner", repositories: [] });
    }));
    const { user, dialog } = await openForm();
    const who = within(dialog).getByRole("radiogroup", { name: "Who sees the YouTrack issues in Kindevai" });
    expect(who).toHaveAccessibleDescription(/may be more than a member may see/);
    const list = await within(dialog).findByRole("radiogroup", { name: "YouTrack project" });
    expect(who.compareDocumentPosition(list) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(within(who).getByRole("radio", { name: "The Owner and the project's members" })).toBeChecked();
    await user.click(within(who).getByRole("radio", { name: "Only the Owner" }));
    await user.click(within(list).getByRole("radio", { name: /Online shop/ }));
    await user.click(within(dialog).getByRole("button", { name: "Save YouTrack project" }));
    await waitFor(() => expect(sent).toEqual([{ shortName: "SHOP", boardAccess: "owner" }]));
  });

  it("shows a link saved earlier that YouTrack does not have", async () => {
    panel([shop], {}, { youtrackProject: "SHPO", youtrackLink: "missing" });
    await renderApp("/projects/p1/tracker");
    expect(await screen.findByText(/YouTrack has no project SHPO/)).toBeInTheDocument();
  });

  it("works in Russian", async () => {
    panel([ops]);
    await renderApp("/projects/p1/tracker", "ru");
    await userEvent.click(await screen.findByRole("button", { name: "Выбрать проект YouTrack" }));
    expect(await screen.findByRole("radio", { name: /уже привязан к проекту «Beta»/ })).toBeDisabled();
  });
});

describe("the offer after creating a project (KIN-322)", () => {
  async function create() {
    server.use(http.get("/api/projects", () => json([])), http.post("/api/projects", () => json(alpha, 201)));
    const user = userEvent.setup();
    await renderApp("/projects");
    await user.click(await screen.findByRole("button", { name: "Create project" }));
    const form = screen.getByRole("form", { name: "New project" });
    await fill(user, within(form).getByLabelText("Name"), "Alpha");
    await user.click(within(form).getByRole("button", { name: "Create project" }));
    await expectStatus("Project “Alpha” created.");
    return user;
  }

  it("offers the link when YouTrack is connected, and takes no for an answer", async () => {
    panel([shop]);
    server.use(http.get("/api/integrations", () => json({ github: null, youtrack: { baseUrl: "https://acme.youtrack.cloud", token: { set: true, updatedAt: at }, updatedAt: at, check: { status: "ok", requestedAt: null, checkedAt: at } } })));
    const user = await create();
    const offer = await screen.findByRole("region", { name: "Link “Alpha” to YouTrack?" });
    // KIN-589: the project is chosen in one place, the project's Tracker tab.
    expect(within(offer).getByRole("link", { name: "Choose a YouTrack project" })).toHaveAttribute("href", expect.stringMatching(/^\/projects\/[^/]+\/tracker#youtrack$/));
    await user.click(within(offer).getByRole("button", { name: "Not now" }));
    expect(screen.queryByRole("region", { name: /to YouTrack\?/ })).not.toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("heading", { level: 1 })).toHaveFocus()); // KIN-635: not on the body
  });

  it("says nothing without YouTrack", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/integrations/youtrack/projects", () => apiError(409, "not_configured")));
    await create();
    expect(screen.queryByRole("region", { name: /to YouTrack\?/ })).not.toBeInTheDocument();
  });

  it("keeps the found projects when a new search fails, says so, and drops them on a refusal (KIN-600)", async () => {
    const many = Array.from({ length: 30 }, (_, i): YouTrackProject => ({ shortName: `P${i}`, name: `Project ${i}`, archived: false, linkedTo: null }));
    panel(many);
    const { user, dialog, client } = await openForm();
    await within(dialog).findByRole("radio", { name: /Project 7/ });
    server.use(http.get("/api/integrations/youtrack/projects", () => apiError(500, "internal")));
    await user.type(within(dialog).getByRole("searchbox"), "zz");
    expect(await within(dialog).findByText(/could not be applied/)).toBeInTheDocument();
    expect(within(dialog).getByRole("radio", { name: /Project 7/ })).toBeInTheDocument();
    expect(within(dialog).getByRole("searchbox")).toHaveValue("zz");
    server.use(http.get("/api/integrations/youtrack/projects", () => apiError(403, "forbidden")));
    await client.invalidateQueries();
    await waitFor(() => expect(within(dialog).queryByRole("radio", { name: /Project 7/ })).not.toBeInTheDocument());
  });

  it("does not say nothing matches a search that failed (KIN-600)", async () => {
    const many = Array.from({ length: 30 }, (_, i): YouTrackProject => ({ shortName: `P${i}`, name: `Project ${i}`, archived: false, linkedTo: null }));
    panel(many);
    const { user, dialog } = await openForm();
    const search = await within(dialog).findByRole("searchbox");
    await user.type(search, "zz");
    await within(dialog).findByText(/Nothing found for/);
    server.use(http.get("/api/integrations/youtrack/projects", () => apiError(500, "internal")));
    await user.type(search, "q");
    await within(dialog).findByText(/could not be applied/);
    expect(within(dialog).queryByText(/Nothing found for/)).not.toBeInTheDocument();
  });
});
