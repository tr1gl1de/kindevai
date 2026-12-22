import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";
import type { AutonomyRequest, AutonomySetting, Project, ProjectAutonomy } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";

// KIN-479: full autonomy, the AI CLI's permission bypass with or without the optional sandbox.
const ask: AutonomySetting = { start: false, merge: false, requireCi: false, releasePr: false, bypassPermissions: false, preset: "ask", level: "review", setBy: "", setAt: null };
const project = { id: "p1", slug: "web", name: "Web", createdAt: "2026-11-24T10:00:00Z", myRole: "owner" } as Project;
const base: ProjectAutonomy = { project: ask, repositories: [{ repository: "acme/web", own: null, inForce: ask }], pause: null,
  exposures: [{ code: "public_repository", repositories: ["acme/web"] }], canEdit: true };

function setup(a: ProjectAutonomy) {
  const puts: AutonomyRequest[] = [];
  let confirmed = false;
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([project])),
    http.get("/api/projects/p1", () => json(project)),
    http.get("/api/projects/p1/autonomy", () => json(a)),
    http.put("/api/projects/p1/autonomy", async ({ request }) => {
      const b = (await request.json()) as AutonomyRequest;
      puts.push(b);
      if (!confirmed)
        return HttpResponse.json({ error: "step_up_required", message: "x", scope: "autonomy:p1", methods: ["password"] }, { status: 403 });
      return json({ ...a, project: { ...a.project, ...b.project, preset: "ask", level: "review" } });
    }),
    http.post("/api/auth/step-up", () => {
      confirmed = true;
      return json({ status: "granted", scope: "autonomy:p1", method: "password" });
    }),
  );
  return puts;
}

describe("full autonomy of the AI CLI (KIN-479)", () => {
  it("is off by default, says plainly what it means, and is switched on with the warnings and a confirmation", async () => {
    const puts = setup(base);
    const user = userEvent.setup();
    const { container } = await renderApp("/projects/p1/autonomy");
    const now = await screen.findByRole("region", { name: "With review" });
    expect(now).not.toHaveTextContent(/permission prompts/);
    await user.click(screen.getByRole("button", { name: "Change" }));
    const form = await screen.findByRole("dialog");
    const box = within(form).getByRole("checkbox", { name: /No permission prompts/ });
    expect(box).not.toBeChecked();
    expect(within(form).queryByRole("list", { name: "What running without permission prompts means" })).not.toBeInTheDocument();
    await user.click(box);
    const means = within(form).getByRole("list", { name: "What running without permission prompts means" });
    expect(means).toHaveTextContent(/Without a sandbox/);
    expect(means).toHaveTextContent(/optional and off by default/);
    expect(means).toHaveTextContent(/Reviewers, planners and chats still only read/);
    expect(within(form).getByRole("list", { name: "Without asking you the agent" })).toHaveTextContent(/without its permission prompts/);
    await expectAccessible(container.ownerDocument.body);
    await user.click(within(form).getByRole("button", { name: "Save autonomy" }));
    const warning = await screen.findByRole("alertdialog");
    expect(puts).toEqual([]); // turning it on loosens: the warnings come first
    await user.click(within(warning).getByRole("button", { name: "I understand, turn it on" }));
    const confirm = await screen.findByRole("alertdialog", { name: /confirm/i });
    await fill(user, within(confirm).getByLabelText(/password/i), "correct horse battery");
    await user.keyboard("{Enter}");
    await expectStatus(/Agent autonomy saved/);
    expect(puts.at(-1)).toEqual({ project: { ...pickOff, bypassPermissions: true }, repositories: {}, acknowledged: ["public_repository", "cli_permission_bypass"] });
  });

  it("always asks to confirm its own warning, also where nothing else is exposed (KIN-479 review)", async () => {
    const puts = setup({ ...base, exposures: [] });
    const user = userEvent.setup();
    await renderApp("/projects/p1/autonomy");
    await user.click(await screen.findByRole("button", { name: "Change" }));
    const form = await screen.findByRole("dialog");
    await user.click(within(form).getByRole("checkbox", { name: /No permission prompts/ }));
    expect(within(form).getByRole("list", { name: "What running without permission prompts means" })).toHaveTextContent(/Switching it off stops/);
    await user.click(within(form).getByRole("button", { name: "Save autonomy" }));
    const warning = await screen.findByRole("alertdialog");
    expect(warning).toHaveTextContent(/without permission prompts/);
    expect(puts).toEqual([]);
    await user.click(within(warning).getByRole("button", { name: "I understand, turn it on" }));
    const confirm = await screen.findByRole("alertdialog", { name: /confirm/i });
    await fill(user, within(confirm).getByLabelText(/password/i), "correct horse battery");
    await user.keyboard("{Enter}");
    await expectStatus(/Agent autonomy saved/);
    expect(puts.at(-1)?.acknowledged).toEqual(["cli_permission_bypass"]);
  });

  it("warns once, linked to the switch, only while it is on, without requiring a sandbox (KIN-523)", async () => {
    setup({ ...base, exposures: [] });
    const user = userEvent.setup();
    await renderApp("/projects/p1/autonomy");
    await user.click(await screen.findByRole("button", { name: "Change" }));
    const form = await screen.findByRole("dialog");
    const box = within(form).getByRole("checkbox", { name: /No permission prompts/ });
    expect(within(form).queryByText(/Warning:/)).not.toBeInTheDocument();
    expect(box).not.toHaveAccessibleDescription(/permission prompts on the runner machine/);
    await user.click(box);
    const warn = within(form).getByText(/Warning:/).closest("p")!;
    expect(warn).toHaveTextContent(/without permission prompts on the runner machine/);
    expect(warn).toHaveTextContent(/sandbox or proxy/);
    expect(box).toHaveAccessibleDescription(/permission prompts on the runner machine/);
    expect(within(form).queryAllByRole("alert")).toHaveLength(0);
    await user.click(box);
    expect(within(form).queryByText(/Warning:/)).not.toBeInTheDocument();
  });

  it("shows the warning in Russian (KIN-523)", async () => {
    setup({ ...base, exposures: [] });
    const user = userEvent.setup();
    await renderApp("/projects/p1/autonomy", "ru");
    await user.click(await screen.findByRole("button", { name: "Изменить" }));
    const form = await screen.findByRole("dialog");
    await user.click(within(form).getByRole("checkbox", { name: /Без запросов разрешений/ }));
    expect(within(form).getByText(/Внимание:/).closest("p")).toHaveTextContent(/песочницу или прокси/);
  });

  it("shows that it is on, and reads naturally in Russian", async () => {
    setup({ ...base, project: { ...ask, bypassPermissions: true, setBy: "owner", setAt: "2026-12-17T10:00:00Z" } });
    await renderApp("/projects/p1/autonomy", "ru");
    const now = await screen.findByRole("region", { name: "С ревью" });
    expect(within(now).getByRole("list", { name: "Не спрашивая вас, агент" })).toHaveTextContent(/без запросов разрешений/);
  });
});

const pickOff = { start: true, merge: false, requireCi: false, releasePr: false, autoDecide: false };
