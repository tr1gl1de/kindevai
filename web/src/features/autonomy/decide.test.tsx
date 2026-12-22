import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";
import type { AutonomyRequest, AutonomySetting, Project, ProjectAutonomy } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";

// KIN-482: when the agent asks for a decision, wait for the owner (default) or take its recommended option.
const ask: AutonomySetting = { start: false, merge: false, requireCi: false, releasePr: false, bypassPermissions: false, autoDecide: false,
  preset: "ask", level: "review", setBy: "", setAt: null };
const project = { id: "p1", slug: "web", name: "Web", createdAt: "2026-11-24T10:00:00Z", myRole: "owner" } as Project;
const base: ProjectAutonomy = { project: ask, repositories: [{ repository: "acme/web", own: null, inForce: ask }], pause: null,
  exposures: [], canEdit: true };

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

describe("decisions the agent asks for (KIN-482)", () => {
  it("waits for the owner by default and is switched to the agent's recommendation with a step-up", async () => {
    const puts = setup(base);
    const user = userEvent.setup();
    const { container } = await renderApp("/projects/p1/autonomy");
    await user.click(await screen.findByRole("button", { name: "Change" }));
    const form = await screen.findByRole("dialog");
    const group = within(form).getByRole("radiogroup", { name: "When the agent asks you to decide" });
    expect(within(group).getByRole("radio", { name: /Wait for my answer/ })).toBeChecked();
    const take = within(group).getByRole("radio", { name: /Take the option the agent recommends/ });
    expect(group).toHaveTextContent(/Telegram/);
    expect(group).toHaveTextContent(/risky plan/);
    await user.click(take);
    expect(within(form).getByRole("list", { name: "Without asking you the agent" })).toHaveTextContent(/option it recommends/);
    await expectAccessible(container.ownerDocument.body);
    await user.click(within(form).getByRole("button", { name: "Save autonomy" }));
    const confirm = await screen.findByRole("alertdialog", { name: /confirm/i });
    await fill(user, within(confirm).getByLabelText(/password/i), "correct horse battery");
    await user.keyboard("{Enter}");
    await expectStatus(/Agent autonomy saved/);
    expect(puts.at(-1)?.project).toEqual({ start: true, merge: false, requireCi: false, releasePr: false, bypassPermissions: false,
      autoDecide: true });
  });

  it("reads naturally in Russian", async () => {
    setup({ ...base, project: { ...ask, autoDecide: true, setBy: "owner", setAt: "2026-12-17T10:00:00Z" } });
    const user = userEvent.setup();
    await renderApp("/projects/p1/autonomy", "ru");
    const now = await screen.findByRole("region", { name: "С ревью" });
    expect(within(now).getByRole("list", { name: "Не спрашивая вас, агент" })).toHaveTextContent(/рекомендованный вариант/);
    await user.click(screen.getByRole("button", { name: "Изменить" }));
    const form = await screen.findByRole("dialog");
    const group = within(form).getByRole("radiogroup", { name: "Когда агент просит вас решить" });
    expect(within(group).getByRole("radio", { name: /Брать вариант, который советует агент/ })).toBeChecked();
  });
});
