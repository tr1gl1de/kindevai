import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { describe, expect, it } from "vitest";
import type { TaskAutonomy, TaskDetail } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, renderApp } from "../../test/render";

const dev = { start: true, merge: true, requireCi: false, releasePr: false, preset: "dev", level: "custom", setBy: "max", setAt: "2026-12-12T10:00:00Z" } as const;
const detail = {
  task: { id: "t1", projectId: "p1", title: "Add login", state: "VERIFYING", planRevision: 1, createdAt: "2026-12-12T10:00:00Z",
    updatedAt: "2026-12-12T10:00:00Z" },
  time: { agentMs: 0, agentStatus: "none", startedAt: null, finishedAt: null }, canManage: true,
} as unknown as TaskDetail;

function setup(a: Partial<TaskAutonomy>) {
  let view: TaskAutonomy = { inForce: dev, askMe: null, pause: null, actions: [], canEdit: true, ...a };
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/tasks/t1", () => json(detail)),
    http.get("/api/tasks/t1/autonomy", () => json(view)),
    http.put("/api/tasks/t1/autonomy", async ({ request }) => {
      const { askMe } = (await request.json()) as { askMe: boolean };
      if (!askMe) {
        return HttpResponse.json({ error: "step_up_required", message: "x", scope: "autonomy_task:t1", methods: ["password"] }, { status: 403 });
      }
      view = { ...view, askMe: { by: "owner", at: "2026-12-12T11:00:00Z" } };
      return json(view);
    }),
  );
}

describe("agent autonomy on the task page", () => {
  it("lists what ran without approval and who allowed it, and says that a pause holds the task", async () => {
    setup({
      pause: { by: "max", at: "2026-12-12T11:00:00Z" },
      actions: [
        { action: "start", planRevision: 2, at: "2026-12-12T10:30:00Z", enabledBy: "max", enabledAt: "2026-12-12T10:00:00Z" },
        { action: "merge", planRevision: 2, repository: "acme/web", at: "2026-12-12T10:40:00Z", enabledBy: "max", enabledAt: "2026-12-12T10:00:00Z" },
        { action: "release_pr", planRevision: 2, repository: "acme/web", url: "https://github.com/acme/web/pull/40", at: "2026-12-12T10:41:00Z",
          enabledBy: "max", enabledAt: "2026-12-12T10:00:00Z" },
        { action: "merge_without_ci", planRevision: 2, repository: "acme/docs", at: "2026-12-12T10:42:00Z", enabledBy: "",
          enabledAt: "0001-01-01T00:00:00Z" },
      ],
    });
    const { container } = await renderApp("/tasks/t1");
    const done = await screen.findByRole("region", { name: "Done without your approval" });
    const [start, merge] = within(done).getAllByRole("listitem");
    expect(start).toHaveTextContent(/Started plan revision 2.*allowed by the project's setting of max/);
    expect(merge).toHaveTextContent(/Merged into dev: acme\/web/);
    expect(within(done).getAllByRole("listitem")[3]).toHaveTextContent(
      /Merged without CI \(no CI checks configured\): acme\/docs.*CI is not required in this project/);
    expect(within(done).getByRole("link", { name: "Pull request into main: acme/web" })).toHaveAttribute("href", "https://github.com/acme/web/pull/40");
    expect(screen.getByText(/Automatic work in this project is paused/)).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("says that the task starts on its own and waits before the merge with review, whatever the old start switch says (KIN-570)", async () => {
    setup({ inForce: { ...dev, start: false, merge: false, level: "review" } });
    await renderApp("/tasks/t1?tab=details");
    expect(await screen.findByText(/starts on its own and merges nothing by itself/)).toBeInTheDocument();
  });

  it("does not say that the task starts on its own while the project is paused (KIN-570)", async () => {
    setup({ pause: { by: "max", at: "2026-12-12T11:00:00Z" } });
    await renderApp("/tasks/t1?tab=details");
    expect(await screen.findByText(/starts on its own|merges into dev by itself/)).toHaveTextContent(/^Paused now\. After you resume:/);
  });

  it("asks about one task at once, and only after a confirmation lets it follow the project again", async () => {
    setup({});
    const user = userEvent.setup();
    await renderApp("/tasks/t1?tab=details");
    const box = await screen.findByRole("checkbox", { name: "Ask me about this task" });
    expect(screen.queryByRole("region", { name: "Done without your approval" })).not.toBeInTheDocument();
    await user.click(box);
    await expectStatus("This task asks the Owner at every step.");
    expect(await screen.findByRole("checkbox", { name: "Ask me about this task" })).toBeChecked();
    await user.click(screen.getByRole("checkbox", { name: "Ask me about this task" }));
    expect(await screen.findByRole("alertdialog", { name: /confirm/i })).toBeInTheDocument();
  });

  it("lists the agent's recommended option taken for its question, in English and Russian (KIN-482)", async () => {
    setup({ actions: [{ action: "decision", planRevision: 1, repository: "acme/web", at: "2026-12-17T10:00:00Z", enabledBy: "max",
      enabledAt: "2026-12-17T09:00:00Z" }] });
    const { container, unmount } = await renderApp("/tasks/t1");
    const done = await screen.findByRole("region", { name: "Done without your approval" });
    expect(within(done).getByRole("listitem")).toHaveTextContent(
      /The agent asked for a decision and took the option it recommended: acme\/web.*allowed by the project's setting of max/);
    await expectAccessible(container);
    unmount();
    await renderApp("/tasks/t1", "ru");
    expect(await screen.findByText(/Агент спросил о решении и взял вариант, который сам советовал: acme\/web/)).toBeInTheDocument();
  });
});
