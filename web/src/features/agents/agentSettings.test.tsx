import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { EffectiveAgentSettings, Me, Project } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";

const at = "2026-12-16T09:00:00Z";
const hashA = "a".repeat(64);
const alpha: Project = { id: "p1", slug: "alpha", name: "Alpha", myRole: "owner", createdAt: at };
const empty = { allow: [], deny: [], ask: [] };
const seen: EffectiveAgentSettings = {
  canApprove: true,
  repositories: [
    {
      repository: "acme/app",
      files: [{ path: ".claude/settings.json", sha256: hashA }],
      repo: { allow: ["Bash(make lint)", "Bash(curl:*)"], deny: ["Bash(rm:*)"], ask: ["Bash(git push:*)"], codexSandbox: "danger-full-access" },
      dropped: [
        { line: "Bash(curl:*)", approved: false, secret: false, runners: [{ id: "r1", name: "laptop" }] },
        { line: "Bash(make lint)", approved: false, secret: false, runners: [{ id: "r1", name: "laptop" }, { id: "r2", name: "box" }] },
      ],
      approval: null,
      more: 0,
      mode: "safe",
      seenAt: at,
    },
  ],
  runners: [
    { id: "r1", name: "laptop", machine: { ...empty, allow: ["Read"], deny: ["Bash(sudo:*)"] }, seenAt: at },
    { id: "r2", name: "box", machine: { ...empty, codexSandbox: "workspace-write", codexNetwork: false }, seenAt: at },
  ],
};

function project(initial: EffectiveAgentSettings, me: Me = owner) {
  const state = { view: initial, posts: [] as unknown[], confirmed: "" };
  const scope = "agent_settings_widen:p1.x";
  server.use(
    http.get("/api/auth/me", () => json(me)),
    http.get("/api/projects/p1", () => json({ ...alpha, myRole: me.role === "owner" ? "owner" : "project_admin" })),
    http.get("/api/projects/p1/agents", () => json({ agents: [], bindings: [] })),
    http.get("/api/projects/p1/agent-settings", () => json(state.view)),
    http.post("/api/projects/p1/agent-settings/approvals", async ({ request }) => {
      const body = (await request.json()) as { allow: string[]; sha256: string };
      if (state.confirmed !== scope) return json({ error: "step_up_required", message: "confirm", scope, methods: ["password"] }, 403);
      state.posts.push(body);
      const r = state.view.repositories[0]!; // the one repository of the fixture
      state.view = {
        ...state.view,
        repositories: [{ ...r, dropped: r.dropped.map((d) => ({ ...d, approved: body.allow.includes(d.line) })),
          approval: { path: ".claude/settings.json", sha256: body.sha256, allow: body.allow, by: "max", at, stale: false } }],
      };
      return json(state.view);
    }),
    http.post("/api/auth/step-up", async ({ request }) => {
      state.confirmed = ((await request.json()) as { scope: string }).scope;
      return json({ status: "granted", scope: state.confirmed, method: "password", expiresAt: at });
    }),
  );
  return state;
}

const section = () => screen.findByRole("region", { name: "Agent settings from the repositories" });

describe("agent settings from the repositories (KIN-425)", () => {
  it("shows what the repository narrows, what was dropped and each runner's settings, and approves chosen lines after a step-up", async () => {
    const state = project(seen);
    const { container } = await renderApp("/projects/p1/agents");
    const user = userEvent.setup();
    const s = await section();
    const repo = within(s).getByRole("region", { name: "acme/app" });
    expect(repo).toHaveTextContent("Never allowed");
    expect(repo).toHaveTextContent("Bash(rm:*)");
    expect(repo).toHaveTextContent("Bash(git push:*)");
    expect(repo).toHaveTextContent("Codex sandbox “danger-full-access”: dropped, cannot be approved");
    expect(repo).toHaveTextContent("Dropped on: laptop, box");
    const machines = within(s).getByRole("region", { name: "Runner settings" });
    expect(machines).toHaveTextContent("Bash(sudo:*)");
    expect(machines).toHaveTextContent("workspace-write, network off");
    await expectAccessible(container);

    await user.click(within(repo).getByRole("checkbox", { name: "Bash(make lint)" }));
    await user.click(within(repo).getByRole("button", { name: "Approve selected lines" }));
    const ask = screen.getByRole("alertdialog", { name: "Let agents in acme/app use these tools?" });
    expect(ask).toHaveTextContent("for this version of the file (aaaaaaaaaaaa) only");
    await user.click(within(ask).getByRole("button", { name: "Approve selected lines" }));
    const stepUp = await screen.findByRole("alertdialog", { name: /^confirm/i });
    await fill(user, within(stepUp).getByLabelText(/password/i), "correct horse battery");
    await user.keyboard("{Enter}");
    await expectStatus("1 line approved");
    expect(state.posts).toEqual([{ repository: "acme/app", path: ".claude/settings.json", sha256: hashA, allow: ["Bash(make lint)"] }]);
    expect(within(await section()).getByRole("region", { name: "acme/app" })).toHaveTextContent("1 line approved by max");
  });

  it("says when the file changed since the approval, and a project admin sees it without approving", async () => {
    const r = seen.repositories[0]!; // the one repository of the fixture
    project(
      { ...seen, canApprove: false,
        repositories: [{ ...r, approval: { path: ".claude/settings.json", sha256: "b".repeat(64), allow: ["Bash(make lint)"], by: "max", at, stale: true } }] },
      { ...owner, role: "user" },
    );
    await renderApp("/projects/p1/agents");
    const repo = within(await section()).getByRole("region", { name: "acme/app" });
    expect(repo).toHaveTextContent("Out of date");
    expect(repo).toHaveTextContent("The file has changed since max approved 1 line");
    expect(within(repo).queryByRole("checkbox")).toBeNull();
    expect(within(repo).queryByRole("button", { name: "Revoke approval" })).toBeNull();
  });

  it("shows a line with a secret masked and does not offer it, and says when the last run's mode takes no allow lines", async () => {
    const r = seen.repositories[0]!; // the one repository of the fixture
    const masked = "Bash(curl -H 'Authorization: Bearer [redacted]";
    project({
      ...seen,
      repositories: [{ ...r, mode: "read-only", dropped: [...r.dropped, { line: masked, approved: false, secret: true, runners: [{ id: "r1", name: "laptop" }] }] }],
      runners: [{ id: "r1", name: "laptop", machine: { ...empty, deny: ["Bash(export TOKEN=[redacted])"] }, seenAt: at }],
    });
    await renderApp("/projects/p1/agents");
    const s = await section();
    const repo = within(s).getByRole("region", { name: "acme/app" });
    expect(repo).toHaveTextContent(masked + " Contains a secret, cannot be approved");
    expect(within(repo).getAllByRole("checkbox")).toHaveLength(2);
    expect(within(repo).queryByRole("checkbox", { name: masked })).toBeNull();
    expect(repo).toHaveTextContent("The last run was read-only: allow lines, approved ones included, do not apply in that mode.");
    expect(within(s).getByRole("region", { name: "Runner settings" })).toHaveTextContent("Bash(export TOKEN=[redacted])");
  });

  it("is in Russian too", async () => {
    project({ canApprove: true, repositories: [], runners: [] });
    await renderApp("/projects/p1/agents", "ru");
    expect(await screen.findByRole("region", { name: "Настройки агентов из репозиториев" })).toHaveTextContent("Настройки ещё не получены");
  });
});
