import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { Project, ReadAccess } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";

const at = "2026-12-14T10:00:00Z";
const alpha: Project = { id: "p1", slug: "alpha", name: "Alpha", myRole: "owner", createdAt: at };
const off: ReadAccess = {
  enabled: false, setBy: "", setAt: null, repositories: 3, public: ["acme/site"],
  runners: [
    { id: "r1", name: "box", supported: true, strict: true },
    { id: "r2", name: "laptop", supported: true, strict: false },
    { id: "r3", name: "old-box", supported: false, strict: false },
  ],
};

/** The project's switch; turning it on is refused until the password was given for this project. */
function project(initial: ReadAccess) {
  const state = { access: initial, puts: [] as boolean[], confirmed: "" };
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects/p1", () => json(alpha)),
    http.get("/api/projects/p1/integrations", () => json({ projectId: "p1", youtrackProject: "", youtrackLink: "", repositories: [] })),
    http.get("/api/projects/p1/read-access", () => json(state.access)),
    http.put("/api/projects/p1/read-access", async ({ request }) => {
      const { enabled } = (await request.json()) as { enabled: boolean };
      if (enabled && state.confirmed !== "read_access:p1") return json({ error: "step_up_required", message: "confirm", scope: "read_access:p1", methods: ["password"] }, 403);
      state.puts.push(enabled);
      state.access = { ...state.access, enabled, setBy: "max", setAt: at };
      return json(state.access);
    }),
    http.post("/api/auth/step-up", async ({ request }) => {
      state.confirmed = ((await request.json()) as { scope: string }).scope;
      return json({ status: "granted", scope: state.confirmed, method: "password", expiresAt: at });
    }),
  );
  return state;
}
const section = (name = "Reading other repositories") => screen.findByRole("region", { name });

describe("reading the project's other repositories (KIN-329)", () => {
  it("is off, says what each runner enforces, and turns on after the warning and the password", async () => {
    const state = project(off);
    const { container } = await renderApp("/projects/p1/repositories");
    const user = userEvent.setup();
    const s = await section();
    expect(within(s).getByRole("heading", { name: "Agents read only the repository they work in" })).toBeInTheDocument();
    const row = (name: string) => within(s).getByRole("row", { name: new RegExp(`^${name} `) });
    expect(row("box")).toHaveTextContent(/Strict sandbox.*mounted read-only/);
    expect(row("laptop")).toHaveTextContent(/No strict sandbox.*runs as the same user as the Kindevai program/);
    expect(row("old-box")).toHaveTextContent(/Not active.*update it/);
    await expectAccessible(container);

    await user.click(within(s).getByRole("button", { name: "Let agents read them" }));
    const ask = screen.getByRole("alertdialog", { name: "Let agents read all repositories of this project?" });
    expect(ask).toHaveTextContent("the AI provider (Claude or Codex), will see the code of all repositories of this project, including those you add later");
    expect(ask).toHaveTextContent("Public: acme/site.");
    expect(state.puts).toEqual([]);
    await user.click(within(ask).getByRole("button", { name: "Let agents read them" }));
    const stepUp = await screen.findByRole("alertdialog", { name: /^confirm/i });
    await fill(user, within(stepUp).getByLabelText(/password/i), "correct horse battery");
    await user.keyboard("{Enter}");
    await expectStatus("Agents may now read the other repositories");
    expect(state.puts).toEqual([true]);
    expect(within(await section()).getByRole("heading", { name: "Agents read all repositories of this project" })).toBeInTheDocument();
    expect(await section()).toHaveTextContent("Set by max");
  });

  it("turns off at once and says what happens to running attempts", async () => {
    const state = project({ ...off, enabled: true, setBy: "max", setAt: at });
    await renderApp("/projects/p1/repositories");
    const user = userEvent.setup();
    await user.click(within(await section()).getByRole("button", { name: "Stop reading" }));
    const ask = screen.getByRole("alertdialog");
    expect(ask).toHaveTextContent("Those already running keep theirs until they end.");
    await user.click(within(ask).getByRole("button", { name: "Stop reading" }));
    await waitFor(() => expect(state.puts).toEqual([false]));
    expect(await within(await section()).findByRole("button", { name: "Let agents read them" })).toBeInTheDocument();
  });

  it("reads in Russian", async () => {
    project(off);
    await renderApp("/projects/p1/repositories", "ru");
    const s = await section("Чтение других репозиториев");
    await userEvent.setup().click(within(s).getByRole("button", { name: "Разрешить читать" }));
    expect(screen.getByRole("alertdialog")).toHaveTextContent("провайдер ИИ (Claude или Codex), увидит код всех репозиториев этого проекта");
  });

  it("is not offered to a project with one repository, nor to anyone but the Owner", async () => {
    project({ ...off, repositories: 1 });
    await renderApp("/projects/p1/repositories");
    await screen.findByRole("region", { name: "Repositories" });
    expect(screen.queryByRole("region", { name: "Reading other repositories" })).not.toBeInTheDocument();
  });
});
