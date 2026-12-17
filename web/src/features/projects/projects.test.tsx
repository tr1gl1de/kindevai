import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { Member, Me, Project } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";

const web: Project = { id: "p1", slug: "web", name: "Web", myRole: "owner", createdAt: "2026-11-24T10:00:00Z" };

function as(me: Me) {
  server.use(http.get("/api/auth/me", () => json(me)));
}

describe("projects", () => {
  it("shows an empty state that offers to create the first project", async () => {
    as(owner);
    const { container } = await renderApp("/projects");
    expect(await screen.findByText("No projects yet")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Create project" })).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("lets the owner create a project with a slug suggested from the name", async () => {
    as(owner);
    const projects: Project[] = [];
    let posted: unknown;
    server.use(
      http.get("/api/projects", () => json(projects)),
      http.post("/api/projects", async ({ request }) => {
        posted = await request.json();
        const p = { ...web, ...(posted as object) } as Project;
        projects.push(p);
        return json(p, 201);
      }),
    );
    await renderApp("/projects");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Create project" }));
    const form = screen.getByRole("form", { name: "New project" });
    await fill(user, within(form).getByLabelText("Name"), "Web App 2");
    expect(within(form).getByLabelText("URL name")).toHaveValue("web-app-2");
    await user.click(within(form).getByRole("button", { name: "Create project" }));
    expect(await screen.findByRole("link", { name: "Web App 2" })).toBeInTheDocument();
    expect(posted).toEqual({ name: "Web App 2", slug: "web-app-2" });
    await expectStatus("Project “Web App 2” created.");
  });

  it("shows a taken slug next to the field", async () => {
    as(owner);
    server.use(http.post("/api/projects", () => apiError(409, "slug_taken")));
    await renderApp("/projects");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Create project" }));
    await fill(user, screen.getByLabelText("Name"), "Web");
    await user.click(screen.getByRole("button", { name: "Create project" }));
    expect(await screen.findByLabelText("URL name")).toHaveAccessibleDescription(/already used/i);
  });

  it("hides owner-only actions from members", async () => {
    as({ id: "u2", login: "bob", role: "user", mustChangePassword: false });
    server.use(http.get("/api/projects", () => json([{ ...web, myRole: "member" }])));
    await renderApp("/projects");
    expect(await screen.findByRole("link", { name: "Web" })).toBeInTheDocument();
    expect(screen.getByText("Member")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Web" }).closest("ul")).toHaveClass("card-rows"); // rows in compact density (KIN-469)
    expect(screen.queryByRole("button", { name: "New project" })).not.toBeInTheDocument();
  });

  it("manages members on the project page with confirmation", async () => {
    as(owner);
    let members: Member[] = [{ userId: "u2", login: "alice", role: "project_admin" }];
    server.use(
      http.get("/api/projects/p1", () => json(web)),
      http.get("/api/projects/p1/members", () => json(members)),
      http.put("/api/projects/p1/members/:login", async ({ params, request }) => {
        if (params.login === "ghost") return apiError(404, "user_not_found");
        const { role } = (await request.json()) as { role: Member["role"] };
        const m: Member = { userId: "u3", login: String(params.login), role };
        members = [...members.filter((x) => x.login !== m.login), m];
        return json(m);
      }),
      http.delete("/api/projects/p1/members/:login", ({ params }) => {
        members = members.filter((x) => x.login !== params.login);
        return new Response(null, { status: 204 });
      }),
    );
    const { container } = await renderApp("/projects/p1/members");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { level: 1, name: "Web" })).toBeInTheDocument();
    expect(await screen.findByRole("cell", { name: "alice" })).toBeInTheDocument();
    await expectAccessible(container);

    expect(screen.queryByRole("textbox")).not.toBeInTheDocument(); // KIN-315: the form opens from its button
    await user.click(screen.getByRole("button", { name: "Add member" }));
    const add = screen.getByRole("dialog", { name: "Add member" });
    await fill(user, within(add).getByLabelText("Login"), "ghost");
    await user.click(within(add).getByRole("button", { name: "Add member" }));
    expect(await within(add).findByLabelText("Login")).toHaveAccessibleDescription(/no user with this login/i);

    await user.clear(within(add).getByLabelText("Login"));
    await fill(user, within(add).getByLabelText("Login"), "bob");
    await user.selectOptions(within(add).getByLabelText("Role"), "member");
    await user.click(within(add).getByRole("button", { name: "Add member" }));
    expect(await screen.findByRole("cell", { name: "bob" })).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Change role of bob" }));
    const change = screen.getByRole("dialog", { name: "Change role of bob" });
    expect(within(change).queryByLabelText("Login")).not.toBeInTheDocument();
    await user.selectOptions(within(change).getByLabelText("Role"), "project_admin");
    expect(within(change).getByLabelText("Role")).toHaveAccessibleDescription(/every task of the project/);
    await user.click(within(change).getByRole("button", { name: "Save role" }));
    await expectStatus("bob now has the role Project admin.");
    expect(members.find((m) => m.login === "bob")?.role).toBe("project_admin");

    await user.click(screen.getByRole("button", { name: "Remove alice" }));
    const dialog = screen.getByRole("alertdialog", { name: "Remove alice from Web?" });
    const cancel = within(dialog).getByRole("button", { name: "Cancel" });
    const confirm = within(dialog).getByRole("button", { name: "Remove" });
    expect(cancel).toHaveFocus();
    await user.tab();
    expect(confirm).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Remove alice" })).toHaveFocus();

    await user.click(screen.getByRole("button", { name: "Remove alice" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Remove" }));
    await expectStatus("alice removed from Web.");
    expect(screen.queryByRole("cell", { name: "alice" })).not.toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 2, name: "Members" })).toHaveFocus();
  });

  it("treats a missing or foreign project as not found", async () => {
    as({ id: "u2", login: "bob", role: "user", mustChangePassword: false });
    server.use(http.get("/api/projects/zzz", () => apiError(404, "not_found")));
    await renderApp("/projects/zzz");
    expect(await screen.findByRole("heading", { level: 1, name: "Project not found" })).toBeInTheDocument();
    expect(within(screen.getByRole("main")).getByRole("link", { name: "Projects" })).toBeInTheDocument();
  });
});

it("treats an already removed member as removed", async () => {
  as(owner);
  let members: Member[] = [{ userId: "u2", login: "alice", role: "member" }];
  server.use(
    http.get("/api/projects/p1", () => json(web)),
    http.get("/api/projects/p1/members", () => json(members)),
    http.delete("/api/projects/p1/members/:login", () => {
      members = [];
      return apiError(404, "membership_not_found");
    }),
  );
  await renderApp("/projects/p1/members");
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "Remove alice" }));
  await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Remove" }));
  await expectStatus("alice removed from Web.");
  expect(await screen.findByText("No members yet")).toBeInTheDocument();
});

it("returns focus to the empty state's Create project button after cancelling", async () => {
  as(owner);
  await renderApp("/projects");
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "Create project" }));
  await user.click(screen.getByRole("button", { name: "Cancel" }));
  expect(screen.getByRole("button", { name: "Create project" })).toHaveFocus();
});

/** KIN-315: the switch is behind the page's menu. */
async function openNotifications(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await screen.findByRole("button", { name: "More actions for Web" }));
  await user.click(screen.getByRole("menuitem", { name: "Notifications" }));
}

// KIN-145: one switch per project page; approvals and critical alerts still arrive.
it("mutes and unmutes the project's notifications from its page", async () => {
  as({ id: "u2", login: "bob", role: "user", mustChangePassword: false });
  let prefs = { language: "ru", disabled: ["alert_raised"], types: ["approval_requested", "alert_raised", "task_finished"],
    telegramLinked: true, mutedProjects: ["p9"] };
  const puts: unknown[] = [];
  server.use(
    http.get("/api/projects/p1", () => json({ ...web, myRole: "member" })),
    http.get("/api/projects/p1/members", () => json([])),
    http.get("/api/notifications/preferences", () => json(prefs)),
    http.put("/api/notifications/preferences", async ({ request }) => {
      const body = (await request.json()) as typeof prefs;
      puts.push(body);
      prefs = { ...prefs, ...body };
      return json(prefs);
    }),
  );
  const { container } = await renderApp("/projects/p1");
  const user = userEvent.setup();
  await openNotifications(user);
  const sw = await screen.findByRole("switch", { name: "Mute notifications for this project" });
  expect(sw).not.toBeChecked();
  expect(sw).toHaveAccessibleDescription(/Approvals and critical alerts still arrive/);
  await expectAccessible(container);
  await user.click(sw);
  await expectStatus("Notifications for Web are muted.");
  expect(sw).toBeChecked();
  expect(screen.getByText("Notifications are muted")).toBeInTheDocument();
  // The rest of the settings are sent back unchanged.
  expect(puts[0]).toEqual({ language: "ru", disabled: ["alert_raised"], mutedProjects: ["p9", "p1"] });
  await user.click(sw);
  await expectStatus("Notifications for Web are on again.");
  expect(sw).not.toBeChecked();
  expect(puts[1]).toEqual({ language: "ru", disabled: ["alert_raised"], mutedProjects: ["p9"] });
});

it("keeps the switch as it was and says why when muting fails", async () => {
  as(owner);
  server.use(
    http.get("/api/projects/p1", () => json(web)),
    http.get("/api/projects/p1/members", () => json([])),
    http.put("/api/notifications/preferences", () => apiError(422, "validation", "mutedProjects")),
  );
  await renderApp("/projects/p1");
  const user = userEvent.setup();
  await openNotifications(user);
  const sw = await screen.findByRole("switch", { name: "Mute notifications for this project" });
  await user.click(sw);
  expect(await within(sw.closest(".mute-project") as HTMLElement).findByRole("alert")).toBeInTheDocument();
  expect(sw).not.toBeChecked();
});

it("offers a retry instead of a wrong switch state when the settings cannot be read", async () => {
  as(owner);
  server.use(
    http.get("/api/projects/p1", () => json(web)),
    http.get("/api/projects/p1/members", () => json([])),
    http.get("/api/notifications/preferences", () => apiError(500, "internal")),
  );
  await renderApp("/projects/p1");
  await openNotifications(userEvent.setup());
  expect(await within(screen.getByRole("dialog")).findByRole("button", { name: "Try again" })).toBeInTheDocument();
  expect(screen.queryByRole("switch")).not.toBeInTheDocument();
});
