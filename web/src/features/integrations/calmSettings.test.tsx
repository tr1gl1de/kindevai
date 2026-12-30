// KIN-683: the setup pages of projects, integrations, agents and the network, calm (docs/design/calm-ui.md).
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import type { AgentSettings, GitHubApp, Integrations, Project } from "../../api/types";
import { en } from "../../i18n/locales/en";
import { ru } from "../../i18n/locales/ru";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";

const project: Project = { id: "p1", slug: "web", name: "Web", myRole: "owner", createdAt: "2026-12-01T10:00:00Z" };

const app = (over: Partial<GitHubApp> = {}): GitHubApp => ({
  appId: 42, privateKey: { set: true, updatedAt: null }, webhookSecret: { set: true, updatedAt: null }, updatedAt: "2026-12-12T10:00:00Z",
  check: { status: "ok", detail: "kindevai-x", requestedAt: null, checkedAt: null }, lastDeliveryAt: null, slug: "kindevai-x",
  installations: [{ account: "acme", url: "https://github.com/settings/installations/7", suspended: false, missing: [], runners: true }], ...over,
});

function integrations(state: Integrations) {
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([project])),
    http.get("/api/integrations", () => json(state)),
    http.get("/api/github/repositories", () => json({ repositories: [] })),
  );
}

const youtrack = (status: "ok" | "failed") => ({
  baseUrl: "https://acme.youtrack.cloud", token: { set: true, updatedAt: null }, updatedAt: "2026-12-12T10:00:00Z",
  check: { status, detail: "robot", requestedAt: null, checkedAt: null },
});

const primaries = (root: ParentNode = document) => root.querySelectorAll(".button.primary");

const sheet = (name: string) => readFileSync(join(dirname(fileURLToPath(import.meta.url)), name), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");

describe("KIN-683 criterion 1: sections parted by air, not cards in cards; one primary in view", () => {
  it("shows each connected system as a flat section with no framed card inside", async () => {
    integrations({ github: app(), youtrack: null });
    const { container } = await renderApp("/integrations");
    const github = await screen.findByRole("region", { name: "GitHub" });
    expect(github).toHaveClass("flat");
    for (const name of ["YouTrack", "Telegram"]) expect(screen.getByRole("region", { name })).toHaveClass("flat");
    expect(github.querySelector(".card:not(.flat)")).toBeNull();
    expect(primaries().length).toBeLessThanOrEqual(1);
    await expectAccessible(container);
  });

  it("parts the systems by the gap between sections and draws no line between rows", () => {
    const css = sheet("integrations.css");
    expect(/\.systems \{([^}]*)\}/.exec(css)![1]).toContain("gap: var(--gap-section)");
    expect(/\.system-row[^{]*\{[^}]*border(-top|-bottom)?:/.test(css)).toBe(false);
  });

  it("frames neither the read access of a project nor the emergency stop", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects/p1", () => json(project)),
      http.get("/api/projects/p1/integrations", () => json({ projectId: "p1", youtrackProject: "", repositories: [] })),
      http.get("/api/projects/p1/read-access", () => json({ enabled: false, repositories: 2, public: [], runners: [], setAt: null, setBy: "" })),
      http.get("/api/github/repositories", () => json({ repositories: [] })),
    );
    await renderApp("/projects/p1/repositories");
    const access = await screen.findByRole("region", { name: "Reading other repositories" });
    expect(access.querySelector(".card:not(.flat)")).toBeNull();
    expect(primaries()).toHaveLength(1);
  });

  it("makes the emergency stop a section, not a card", async () => {
    const settings: AgentSettings = { switches: [{ agent: "claude", enabled: true, set: false, updatedBy: "", updatedAt: null }], bindings: [], cooldowns: [] };
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/agents", () => json(settings)),
      http.get("/api/runners", () => json([])),
    );
    await renderApp("/agents");
    const stop = await screen.findByRole("region", { name: "Emergency stop" });
    expect(stop).toHaveClass("page-section");
    expect(stop.querySelector(".card")).toBeNull();
    expect(primaries()).toHaveLength(0);
  });

  it("keeps one primary button when a new project is offered its YouTrack link", async () => {
    let projects: Project[] = [{ ...project, id: "p0", name: "Old", slug: "old" }];
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json(projects)),
      http.post("/api/projects", () => {
        projects = [...projects, project];
        return json(project, 201);
      }),
      http.get("/api/integrations", () => json({ github: null, youtrack: youtrack("ok") })),
      http.get("/api/projects/p1/integrations", () => json({ projectId: "p1", youtrackProject: "", repositories: [] })),
    );
    await renderApp("/projects");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "New project" }));
    await user.click(screen.getByLabelText("Name"));
    await user.paste("Web");
    await user.click(screen.getByRole("button", { name: "Create project" }));
    await screen.findByRole("link", { name: "Choose a YouTrack project" });
    expect(primaries()).toHaveLength(1);
  });
});

describe("KIN-683 criterion 2: connected and configured are a quiet line, a tone only where action is needed", () => {
  const badge = (region: HTMLElement, text: string) => within(region).getByText(text).closest(".badge")!;

  it("says Connected and the installed account without a tint", async () => {
    integrations({ github: app(), youtrack: youtrack("ok") });
    await renderApp("/integrations");
    const github = await screen.findByRole("region", { name: "GitHub" });
    for (const [region, word] of [[github, "Connected"], [screen.getByRole("region", { name: "YouTrack" }), "Connected"]] as const) {
      expect(badge(region, word)).toHaveClass("tone-neutral");
    }
  });

  it("tints a failed connection and one that is missing", async () => {
    integrations({ github: null, youtrack: youtrack("failed") });
    await renderApp("/integrations");
    const yt = await screen.findByRole("region", { name: "YouTrack" });
    expect(yt.querySelector(".system-state .badge")).toHaveClass("tone-danger");
    expect(screen.getByRole("region", { name: "GitHub" }).querySelector(".system-state .badge")).toHaveClass("tone-warning");
  });

  it("tints no good state of a program", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/agents", () => json({ switches: [{ agent: "claude", enabled: true, set: false, updatedBy: "", updatedAt: null }], bindings: [], cooldowns: [] })),
      http.get("/api/runners", () => json([])),
    );
    await renderApp("/agents");
    const enabled = await screen.findByText("Enabled");
    expect(enabled.closest(".badge")).toHaveClass("tone-neutral");
  });
});

describe("KIN-683 criterion 2: no good state is tinted on the other pages either", () => {
  it("leaves a readable repository, its main mark and a strict machine untinted", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects/p1", () => json(project)),
      http.get("/api/projects/p1/integrations", () =>
        json({ projectId: "p1", youtrackProject: "", repositories: [{
          id: "a", fullName: "acme/web", integrationBranch: "dev", protectedBranches: ["main"], main: true,
          github: { installed: true, defaultBranch: "main", protection: "protected", unprotected: [], noBranchRules: false, branchMissing: false, sync: { status: "ok", requestedAt: null, checkedAt: null } },
        }] })),
      http.get("/api/projects/p1/read-access", () =>
        json({ enabled: false, repositories: 2, public: [], runners: [{ id: "r1", name: "wsl-box", supported: true, strict: true }], setAt: null, setBy: "" })),
      http.get("/api/github/repositories", () => json({ repositories: [] })),
    );
    await renderApp("/projects/p1/repositories");
    const repos = await screen.findByRole("region", { name: "Repositories" });
    expect((await within(repos).findByText(en.repositories.state_ok)).closest(".badge")).toHaveClass("tone-neutral");
    expect(within(repos).getByText(en.repositories.main).closest(".badge")).toBeNull();
    const access = await screen.findByRole("region", { name: "Reading other repositories" });
    expect((await within(access).findByText(en.readAccess.state_strict)).closest(".badge")).toHaveClass("tone-neutral");
  });

  it("leaves a passed network test untinted", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/network/profiles", () => json([])),
      http.get("/api/network/assignments", () => json([])),
      http.get("/api/network/tests", () => json([{ id: "t1", runnerId: "r1", profileId: "", status: "ok", code: "", detail: "", expectedIpv4: "", expectedIpv6: "", observedIpv4: "", observedIpv6: "", checks: [], durationMs: 1, requestedAt: "2026-12-12T10:00:00Z", completedAt: "2026-12-12T10:00:00Z" }])),
      http.get("/api/runners", () => json([{ id: "r1", status: "approved", hostname: "wsl-box", projects: [] }])),
      http.get("/api/projects", () => json([])),
    );
    await renderApp("/network");
    const tests = await screen.findByRole("table", { name: en.network.recentTests });
    expect(within(tests).getByText(en.network.status_ok).closest(".badge")).toHaveClass("tone-neutral");
  });
});

describe("KIN-683: a permission default, a consequence for access and a precondition are never folded", () => {
  it("describes the fields of a network profile with them", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/network/profiles", () => json([])),
      http.get("/api/network/assignments", () => json([])),
      http.get("/api/network/tests", () => json([])),
      http.get("/api/runners", () => json([])),
      http.get("/api/projects", () => json([])),
    );
    await renderApp("/network");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: en.network.newProfile }));
    const mode = screen.getByLabelText(en.network.enforcement);
    expect(mode).toHaveAccessibleDescription(/Agents keep the machine's own internet access/);
    await user.selectOptions(mode, "strict");
    expect(mode).toHaveAccessibleDescription(/Needs Linux or WSL2/);
    expect(screen.getByLabelText(en.network.expectedIpv4)).toHaveAccessibleDescription(/up to \/24.*only where the machine's check is on/i);
    await user.click(screen.getByText(en.network.more));
    expect(screen.getByLabelText(en.network.allow)).toHaveAccessibleDescription(/Empty: no limit.*api\.anthropic\.com.*GitHub.*YouTrack/);
  });

  it.each([
    ["en", en, { "githubConnect.administrationHint": /Off: no GitHub runners.*repository settings.*never/, "githubCandidate.changeAccess": /lose access.*webhook secret.*at once/, "intake.usersHint": /allowed to start agents/, "network.assignmentsIntro": /never weakens the checks/, "integrations.changeConsequence": /unsent comments.*new address/i, "integrations.repositoriesHint": /agents never write to main or master/ }],
    ["ru", ru, { "githubConnect.administrationHint": /настройки репозитория/, "githubCandidate.changeAccess": /потеряют доступ.*сразу/, "intake.usersHint": /запуск/, "network.assignmentsIntro": /не ослабляет проверки/, "integrations.changeConsequence": /на новый адрес/, "integrations.repositoriesHint": /агенты никогда не пишут в main и master/i, "integrations.tokenHint": /от имени которого будет работать Kindevai/, "network.allowHint": /Пусто: без ограничения/, "network.enforcementHint_strict": /Linux или WSL2/ }],
  ])("says them in the visible %s text", (_, bundle, wanted) => {
    for (const [key, pattern] of Object.entries(wanted)) {
      const value = key.split(".").reduce<unknown>((o, k) => (o as Record<string, unknown> | undefined)?.[k], bundle);
      expect([key, value]).toEqual([key, expect.stringMatching(pattern)]);
    }
  });
});

describe("KIN-683 criterion 3: a hint is one line, the long part is under a disclosure", () => {
  const hints = [
    "integrations.intro", "integrations.repositoriesHint", "integrations.baseUrlHint", "integrations.tokenHint", "integrations.changeHint",
    "githubConnect.administrationHint", "githubCandidate.changeHint", "githubCandidate.changeAccess", "integrations.changeConsequence", "intake.autoPlanHint", "intake.usersHint", "intake.statesHint",
    "network.intro", "network.assignmentsIntro", "network.enforcementHint_off", "network.enforcementHint_strict", "network.expectedIpHint", "network.allowHint",
    "agents.projectIntro", "agents.emergencyText", "readAccess.intro", "projects.trackerHint",
  ];
  const at = (bundle: object, key: string) => key.split(".").reduce<unknown>((o, k) => (o as Record<string, unknown>)[k], bundle) as string;
  const bundles = { en, ru };

  it.each(Object.entries(bundles))("keeps the %s hints short", (_, bundle) => {
    expect(hints.map((k) => [k, at(bundle, k)] as const).filter(([, v]) => v.length > 110)).toEqual([]);
  });

  it("folds the rest of the network's introduction", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/network/profiles", () => json([])),
      http.get("/api/network/assignments", () => json([])),
      http.get("/api/network/tests", () => json([])),
      http.get("/api/runners", () => json([])),
      http.get("/api/projects", () => json([])),
    );
    await renderApp("/network");
    const link = await screen.findByRole("link", { name: /confirm the address/ });
    expect(link.closest("details")).not.toHaveAttribute("open");
  });
});
