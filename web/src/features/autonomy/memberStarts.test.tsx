import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";
import type { AutonomySetting, Project, ProjectAutonomy } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";

const ask: AutonomySetting = { start: false, merge: false, requireCi: false, releasePr: false, preset: "ask", level: "review", setBy: "", setAt: null };
const project = { id: "p1", slug: "web", name: "Web", createdAt: "2026-11-24T10:00:00Z", myRole: "owner", canStartAgent: true } as Project;
const autonomy: ProjectAutonomy = { project: ask, repositories: [{ repository: "acme/web", own: { ...ask, merge: true, preset: "custom", level: "custom" }, inForce: ask }],
  pause: null, exposures: [], memberTasks: null, canEdit: true };

/** The API with a step-up for what allows more; puts are the accepted and refused bodies. */
function setup(starts: { enabled: boolean; decided: boolean }) {
  const puts: unknown[] = [];
  let confirmed = false;
  const stepUp = (scope: string) => HttpResponse.json({ error: "step_up_required", message: "x", scope, methods: ["password"] }, { status: 403 });
  const view = (v: { enabled: boolean; decided: boolean }) => ({ ...v, setBy: v.decided ? "owner" : "", setAt: v.decided ? "2026-12-15T10:00:00Z" : null, canEdit: true });
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([project])),
    http.get("/api/projects/p1", () => json(project)),
    http.get("/api/projects/p1/autonomy", () => json(autonomy)),
    http.get("/api/projects/p1/member-starts", () => json(view(starts))),
    http.put("/api/projects/p1/member-starts", async ({ request }) => {
      const b = (await request.json()) as { enabled: boolean };
      puts.push(b);
      return b.enabled && !confirmed ? stepUp("member_starts:p1") : json(view({ enabled: b.enabled, decided: true }));
    }),
    http.put("/api/projects/p1/autonomy", async ({ request }) => {
      puts.push(await request.json());
      return confirmed ? json({ ...autonomy, memberTasks: { by: "owner", at: "2026-12-15T10:00:00Z" } }) : stepUp("autonomy:p1");
    }),
    http.post("/api/auth/step-up", async ({ request }) => {
      confirmed = true;
      return json({ status: "granted", scope: ((await request.json()) as { scope: string }).scope, method: "password" });
    }),
  );
  return puts;
}

async function confirm(user: ReturnType<typeof userEvent.setup>, name: string) {
  await user.click(await screen.findByRole("button", { name }));
  await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name }));
}
async function password(user: ReturnType<typeof userEvent.setup>) {
  const dialog = await screen.findByRole("alertdialog", { name: /confirm/i });
  await fill(user, within(dialog).getByLabelText(/password/i), "correct horse battery");
  await user.keyboard("{Enter}");
}

describe("members start agents (KIN-384)", () => {
  it("is off in a project from before the setting, until the Owner allows it with a confirmation", async () => {
    const user = userEvent.setup();
    const puts = setup({ enabled: false, decided: false });
    const { container } = await renderApp("/projects/p1/autonomy");
    expect(await screen.findByText(/you have not decided/)).toBeInTheDocument();
    await expectAccessible(container);
    await confirm(user, "Let members start agents");
    await password(user);
    await expectStatus(/Members can start agents/);
    expect(puts).toEqual([{ enabled: true }, { enabled: true }]);
    expect(await screen.findByText(/asks you twice about every task of a member/)).toBeInTheDocument();
  });

  it("stops members' starts at once", async () => {
    const user = userEvent.setup();
    const puts = setup({ enabled: true, decided: true });
    await renderApp("/projects/p1/autonomy");
    await confirm(user, "Stop members from starting agents");
    await expectStatus(/no longer start agents/);
    expect(puts).toEqual([{ enabled: false }]);
  });

  it("lets members' tasks follow the setting without changing the rest of it", async () => {
    const user = userEvent.setup();
    const puts = setup({ enabled: true, decided: true });
    await renderApp("/projects/p1/autonomy");
    await confirm(user, "Stop asking about members' tasks");
    await password(user);
    await expectStatus(/Members' tasks follow the project's setting/);
    const off = { start: false, merge: false, requireCi: false, releasePr: false, bypassPermissions: false, autoDecide: false };
    expect(puts.at(-1)).toEqual({ project: off, repositories: { "acme/web": { ...off, merge: true } }, memberTasks: true, acknowledged: [] });
  });

  it("says that following the setting never merges a member's work with review (KIN-570)", async () => {
    const user = userEvent.setup();
    setup({ enabled: true, decided: true });
    await renderApp("/projects/p1/autonomy");
    await user.click(await screen.findByRole("button", { name: "Stop asking about members' tasks" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog).toHaveTextContent(/With review, every merge still waits for you/);
    expect(dialog).not.toHaveTextContent(/low-risk tasks always/);
  });

  it("does not promise an approval of each start and merge where members' tasks already follow the setting (KIN-570)", async () => {
    const user = userEvent.setup();
    setup({ enabled: false, decided: true });
    server.use(http.get("/api/projects/p1/autonomy", () => json({ ...autonomy, memberTasks: { by: "owner", at: "2026-12-15T10:00:00Z" } })));
    await renderApp("/projects/p1/autonomy");
    await user.click(await screen.findByRole("button", { name: "Let members start agents" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog).not.toHaveTextContent(/You still approve/);
    expect(dialog).toHaveTextContent(/follow the project's setting/);
  });

  it("tells the Owner once about older projects, and closing it decides nothing", async () => {
    const user = userEvent.setup();
    setup({ enabled: false, decided: false });
    const sent: unknown[] = [];
    let open = true;
    server.use(
      http.get("/api/member-starts/notice", () => json({ projects: open ? [{ id: "p1", name: "Web" }] : [] })),
      http.post("/api/member-starts/notice", async ({ request }) => {
        sent.push(await request.json());
        open = false;
        return json({ projects: [] });
      }),
    );
    const { client } = await renderApp("/");
    client.setQueryData(["member-starts", "p1"], { enabled: false, decided: false, setBy: "", setAt: null, canEdit: true });
    const notice = await screen.findByRole("region", { name: "Members can start agents if you allow it" });
    expect(notice).toHaveTextContent("Projects: Web.");
    await user.click(within(notice).getByRole("button", { name: "Leave as it is" }));
    await waitFor(() => expect(screen.queryByRole("region", { name: "Members can start agents if you allow it" })).not.toBeInTheDocument());
    expect(sent).toEqual([{ projects: ["p1"], allow: false }]);
    expect(client.getQueryState(["member-starts", "p1"])?.isInvalidated).toBe(true); // the project's tab reads the answer
  });
});
