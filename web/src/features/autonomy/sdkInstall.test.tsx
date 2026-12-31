// The project's switch "machines install a missing SDK": on by default, only the Owner sees and changes it.
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { AutonomySetting, Me, Project, ProjectAutonomy, ProjectSdkInstall } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, renderApp } from "../../test/render";

const ask: AutonomySetting = { start: false, merge: false, requireCi: false, releasePr: false, preset: "ask", level: "review", setBy: "", setAt: null };
const project = { id: "p1", slug: "web", name: "Web", createdAt: "2026-11-24T10:00:00Z", myRole: "owner" } as Project;
const autonomy: ProjectAutonomy = { project: ask, repositories: [{ repository: "acme/web", own: null, inForce: ask }], pause: null, exposures: [], canEdit: true };
const byDefault: ProjectSdkInstall = { enabled: true, decided: false, setBy: "", setAt: null };
const decided = (enabled: boolean): ProjectSdkInstall => ({ enabled, decided: true, setBy: "owner", setAt: "2026-12-15T10:00:00Z" });

function setup(now: ProjectSdkInstall, me: Me = owner) {
  const calls = { gets: 0, puts: [] as unknown[] };
  server.use(
    http.get("/api/auth/me", () => json(me)),
    http.get("/api/projects", () => json([project])),
    http.get("/api/projects/p1", () => json({ ...project, myRole: me.role === "owner" ? "owner" : "project_admin" })),
    http.get("/api/projects/p1/autonomy", () => json({ ...autonomy, canEdit: me.role === "owner" })),
    http.get("/api/projects/p1/sdk-install", () => {
      calls.gets++;
      return me.role === "owner" ? json(now) : apiError(403, "forbidden");
    }),
    http.put("/api/projects/p1/sdk-install", async ({ request }) => {
      const b = (await request.json()) as { enabled: boolean };
      calls.puts.push(b);
      return json(decided(b.enabled));
    }),
  );
  return calls;
}

async function confirm(user: ReturnType<typeof userEvent.setup>, name: string) {
  await user.click(await screen.findByRole("button", { name }));
  await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name }));
}

describe("the project's switch for installing missing SDKs", () => {
  it.each([
    ["en", "Missing SDKs", /install a missing Go or Node\.js by themselves/, "On by default.", "Stop installing SDKs", /will install nothing new/,
      "Machines no longer install SDKs.", /install nothing by themselves/, "Set by owner,"],
    ["ru", "Недостающие SDK", /сами ставят недостающий Go или Node\.js/, "Включено по умолчанию.", "Запретить установку SDK", /ничего нового ставить не будут/,
      "Машины больше не устанавливают SDK.", /сами ничего не устанавливают/, "Настроил\\(а\\) owner,"],
  ] as const)("is on until the Owner turns it off, with a confirmation, in %s", async (lng, title, on, def, turnOff, question, saved, off, by) => {
    const user = userEvent.setup();
    const calls = setup(byDefault);
    const { container } = await renderApp("/projects/p1/autonomy", lng);
    const card = within(await screen.findByRole("region", { name: title }));
    expect(card.getByText(on)).toBeInTheDocument();
    expect(card.getByText(def)).toBeInTheDocument();
    await expectAccessible(container);
    await user.click(card.getByRole("button", { name: turnOff }));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText(question)).toBeInTheDocument();
    expect(calls.puts).toEqual([]); // nothing is saved before the confirmation
    await user.click(within(dialog).getByRole("button", { name: turnOff }));
    await expectStatus(saved);
    expect(calls.puts).toEqual([{ enabled: false }]);
    expect(await card.findByText(off)).toBeInTheDocument();
    expect(card.getByText(new RegExp(by))).toBeInTheDocument();
    expect(card.queryByText(def)).not.toBeInTheDocument();
  });

  it("turns it on again after saying what a machine then downloads and from where", async () => {
    const user = userEvent.setup();
    const calls = setup(decided(false));
    await renderApp("/projects/p1/autonomy");
    await user.click(await screen.findByRole("button", { name: "Let machines install SDKs" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText(/from go\.dev or nodejs\.org/)).toBeInTheDocument();
    expect(within(dialog).getByText(/without root/)).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Let machines install SDKs" }));
    await expectStatus("Machines install missing SDKs.");
    expect(calls.puts).toEqual([{ enabled: true }]);
    expect(await screen.findByRole("button", { name: "Stop installing SDKs" })).toBeInTheDocument();
  });

  it("leaves the setting as it was when the Owner cancels", async () => {
    const user = userEvent.setup();
    const calls = setup(byDefault);
    await renderApp("/projects/p1/autonomy");
    await user.click(await screen.findByRole("button", { name: "Stop installing SDKs" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    expect(calls.puts).toEqual([]);
  });

  it("says that the machine's own switch still counts", async () => {
    setup(byDefault);
    await renderApp("/projects/p1/autonomy");
    expect(await screen.findByText("--sdk-install")).toBeInTheDocument();
    expect(screen.getByText(/runs as root, installs nothing/)).toBeInTheDocument();
  });

  it("says what was refused and keeps the setting", async () => {
    const user = userEvent.setup();
    setup(byDefault);
    server.use(http.put("/api/projects/p1/sdk-install", () => apiError(500, "internal")));
    await renderApp("/projects/p1/autonomy");
    await confirm(user, "Stop installing SDKs");
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Stop installing SDKs" })).toBeInTheDocument();
  });

  it("is neither shown to nor asked for by anybody but the Owner", async () => {
    const admin: Me = { ...owner, id: "u2", login: "ann", role: "user" };
    const calls = setup(byDefault, admin);
    await renderApp("/projects/p1/autonomy");
    expect(await screen.findByText(/Only the Owner can change this/)).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Missing SDKs" })).not.toBeInTheDocument();
    expect(calls.gets).toBe(0);
  });
});
