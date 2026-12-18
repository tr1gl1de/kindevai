// KIN-294: the pictures of the documentation site (docs/site), one entry per picture. `make docs-screenshots` shoots
// every entry in EN and RU, light and dark, from the demo dataset; `make test-docs-shots` only checks that everything
// a step points at still exists. A mark's number is the number of the step in the guide, and its text comes from the
// UI strings (src/i18n), so a renamed button changes the picture, and guide.test.ts asks for the new name in the text.
import type { Locator, Page } from "@playwright/test";
import { en } from "../../src/i18n/locales/en.ts";
import { ru } from "../../src/i18n/locales/ru.ts";
import type { Ids } from "../support/demo";
import type { Lang } from "../support/matrix";
import { screens, type Screen } from "../support/screens";

export type T = (key: string) => string;

/** A UI string by its key. A missing key throws: the string a guide points at is gone. */
export function translate(lang: Lang): T {
  return (key) => {
    let v: unknown = lang === "ru" ? ru : en;
    for (const part of key.split(".")) v = (v as Record<string, unknown> | undefined)?.[part];
    if (typeof v !== "string") throw new Error(`no UI string ${key} (${lang})`);
    return v;
  };
}

/** What the reader looks for in the text: the fixed start of a string with values in it ("Approve revision {{number}}"). */
export const visibleName = (s: string) => s.split("{{")[0]!.trim();

export interface Mark {
  /** The UI string the step names. */
  key: string;
  find: (scope: Page | Locator, t: T) => Locator;
}

/** Only what opening the page needs; see Screen (e2e/support/screens.ts). */
type Open = Partial<Omit<Screen, "name" | "open">> & Pick<Screen, "path">;

export interface Shot {
  /** File name stem: docs/site/content/assets/screens/<key>-<theme>-<lang>.webp; a guide writes `![…](shot:<key>)`. */
  key: string;
  screen: Open;
  /** Brings the page into the state of the step (opens a form, fills it in). */
  act?: (page: Page, t: T) => Promise<void>;
  /** The part of the page in the picture; without it the page with its menu, down to `height`. */
  crop?: (page: Page, t: T) => Locator;
  height?: number;
  marks?: Mark[];
}

const start = (t: string) => new RegExp(`^${t.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}`);
/** A button by its whole name; a name with a value in it ("Approve revision {{number}}") by its start. */
const button = (key: string): Mark => ({
  key,
  find: (s, t) => (t(key).includes("{{") ? s.getByRole("button", { name: start(visibleName(t(key))) }) : s.getByRole("button", { name: t(key), exact: true })),
});
/** A button whose accessible name says more than its text ("Refresh acme/shop from GitHub"). */
const labelled = (key: string): Mark => ({ key, find: (s, t) => s.getByRole("button").filter({ hasText: new RegExp(`${start(t(key)).source}$`) }) });
const link = (key: string): Mark => ({ key, find: (s, t) => s.getByRole("link", { name: start(t(key)) }) });
const field = (key: string): Mark => ({ key, find: (s, t) => s.getByLabel(t(key), { exact: true }).and(s.locator("input, select, textarea")) });
const choice = (key: string): Mark => ({ key, find: (s, t) => s.locator("label").filter({ hasText: start(visibleName(t(key))) }) });
const menu = (key: string): Mark => ({ key, find: (s, t) => s.locator("#main-nav").getByRole("link", { name: start(t(key)) }) });
const at = (key: string, find: Mark["find"]): Mark => ({ key, find });

/** The whole page without the menu. It has its own margins. */
export const main = (page: Page) => page.locator("#main");
const dialog = (page: Page) => page.getByRole("dialog");
const region = (key: string) => (page: Page, t: T) => page.getByRole("region", { name: t(key), exact: true });

/** The state of a screen the visual suite already fakes, so both show the same. */
const visual = (name: string): Open => {
  const hit = screens.find((s) => s.name === name);
  if (!hit) throw new Error(`no screen ${name} in e2e/support/screens.ts`);
  const { name: _name, open: _open, ...rest } = hit;
  return rest;
};

const NOW = "2026-12-01T09:00:00Z";
const addRunner = visual("runner-add");
const youtrack = {
  baseUrl: "https://yourcompany.youtrack.cloud", token: { set: true, updatedAt: NOW }, updatedAt: NOW,
  check: { status: "ok", detail: "kindevai-bot", requestedAt: NOW, checkedAt: NOW },
};
const youtrackProjects = {
  projects: [
    { shortName: "SHOP", name: "Online shop", archived: false, linkedTo: null },
    { shortName: "OPS", name: "Operations", archived: false, linkedTo: { id: "ops", name: "Platform" } },
    { shortName: "SUP", name: "Support", archived: false, linkedTo: null },
  ],
  total: 3, truncated: false, readAt: NOW, check: { status: "ok", requestedAt: null, checkedAt: NOW },
};
const profile = {
  id: "office", name: "Office proxy", proxy: { scheme: "http", host: "proxy.example.com", port: 3128, username: "kindevai", url: "http://kindevai@proxy.example.com:3128" },
  passwordSet: true, enforcement: "monitor", dns: "system", failClosed: true, expectedIpv4: "203.0.113.10", expectedIpv6: "",
  allow: [], diagnosticUrl: "", assigned: [{ level: "system", target: "" }], createdAt: NOW, updatedAt: NOW,
};

/** A saved profile, applied everywhere, and a passed test on build-01. */
const withProfile: Open = {
  path: () => "/network",
  answers: { "/api/network/profiles": [profile], "/api/network/assignments": [{ level: "system", target: "", profileId: "office" }] },
  answer: {
    path: /^\/api\/network\/tests$/,
    json: async (get) => [{
      id: "t1", runnerId: ((await get("/api/runners")) as { id: string; hostname: string }[]).find((r) => r.hostname === "build-01")!.id, profileId: "office",
      status: "ok", code: "", detail: "", expectedIpv4: "203.0.113.10", expectedIpv6: "", observedIpv4: "203.0.113.10", observedIpv6: "",
      checks: [["anthropic", "api.anthropic.com", 84], ["openai", "api.openai.com", 91], ["github", "github.com", 47]].map(([name, host, latencyMs]) => ({ name, host, ok: true, code: "", latencyMs })),
      durationMs: 640, requestedAt: "2026-12-01T08:57:00Z", completedAt: "2026-12-01T08:57:01Z",
    }],
  },
};

const card = { title: "Show a receipt link after payment", text: "After a successful payment the page shows a **Download receipt** link.\n\nDone when:\n- the link opens the PDF receipt;\n- a failed payment shows no link;\n- `npm test` covers both cases." };

/** The wizard of GitHub Actions runners, walked to step `n` (1–4) with a plan that fits the server. */
async function wizard(page: Page, t: T, n: number) {
  const next = page.getByRole("button", { name: t("ghDeploy.next") });
  if (n > 1) await next.click();
  if (n > 2) {
    await page.getByRole("radio", { name: "acme-payments/checkout-web" }).check();
    await next.click();
    // KIN-409: sliders (ui/Slider); the range takes the value like a person's drag would.
    for (const [key, value] of [["ghDeploy.count", "1"], ["ghDeploy.cpu", "2"], ["ghDeploy.memory", "4"]] as const) {
      await page.getByRole("slider", { name: t(key), exact: true }).fill(value);
    }
  }
  if (n > 3) await next.click();
}
const stepCard = (page: Page, t: T) => page.locator(".card").filter({ has: page.getByRole("button", { name: t("ghDeploy.next") }) }).last();
const deploy: Open = { path: (ids: Ids) => `/github-runners/new?server=${ids.runner}` };

export const shots: Shot[] = [
  // Install the panel
  {
    key: "setup-owner",
    screen: visual("setup-wizard"),
    act: async (page, t) => {
      await page.getByLabel(t("setup.login")).fill("maria");
      await page.getByLabel(t("setup.platformName")).fill("Acme Kindevai");
    },
    crop: (page) => page.locator("main"),
    marks: [field("setup.token"), field("setup.login"), field("setup.password"), field("setup.platformName"), button("setup.submit")],
  },
  { key: "setup-guide", screen: visual("setup-cli"), crop: (page) => page.locator(".setup-card") },
  { key: "overview", screen: { path: () => "/" }, height: 820 },

  // GitHub
  {
    key: "github-connect",
    screen: visual("integrations-github-new"),
    act: async (page, t) => page.getByRole("button", { name: t("githubConnect.connect") }).click(),
    crop: (page, t) => page.getByRole("form", { name: t("githubConnect.form") }),
    marks: [at("githubConnect.account", (s, t) => s.getByRole("radiogroup", { name: t("githubConnect.account") })), choice("githubConnect.administration"), button("githubConnect.connect")],
  },
  {
    key: "github-install",
    screen: visual("integrations-github-install"),
    crop: (page, t) => page.locator(".card").filter({ has: page.getByText(t("githubConnect.notInstalledTitle")) }).last(),
    marks: [link("githubConnect.install"), button("githubConnect.checkAgain")],
  },
  {
    key: "github-manual",
    screen: visual("integrations-github-new"),
    act: async (page, t) => {
      await page.getByRole("button", { name: t("githubConnect.manualSummary") }).click();
      await page.getByLabel(t("github.appId")).fill("2104417");
    },
    crop: dialog,
    marks: [field("github.appId"), field("github.privateKey"), field("github.webhookSecret"), button("github.save")],
  },

  // A machine
  { key: "runners-list", screen: { path: () => "/machines" }, height: 620, marks: [menu("nav.machines"), button("runners.add")] },
  {
    key: "runner-add",
    screen: addRunner,
    act: async (page, t) => {
      await page.getByRole("button", { name: t("runners.add") }).click();
    },
    crop: dialog,
    marks: [button("runners.copyCommand"), button("runners.copyToken")],
  },
  {
    key: "runner-approve",
    screen: {
      ...addRunner,
      answer: {
        path: /^\/api\/runners\/enrollment-tokens$/,
        json: async (get) => {
          const pending = ((await get("/api/runners")) as { id: string; status: string }[]).find((r) => r.status === "pending");
          return [{ id: "visual", state: "used", createdAt: NOW, expiresAt: "2026-12-01T09:10:00Z", runnerId: pending?.id }];
        },
      },
    },
    act: async (page, t) => {
      await page.getByRole("button", { name: t("runners.add") }).click();
      await dialog(page).getByRole("checkbox").first().check();
    },
    crop: dialog,
    marks: [at("runners.fingerprint", (s) => s.locator(".fingerprint")), at("runners.projectsLegend", (s, t) => s.getByRole("group", { name: t("runners.projectsLegend") })), button("runners.approve")],
  },
  {
    key: "runner-tools",
    screen: { path: (ids) => `/machines/${ids.runner}?tab=access` },
    crop: (page, t) => page.locator(".card, section").filter({ has: page.getByRole("heading", { name: t("runners.capabilities") }) }).last(),
  },

  {
    // A new machine behind a VPN: online, its address measured, nothing chosen yet.
    key: "runner-ipv4",
    screen: {
      path: (ids) => `/machines/${ids.runner}`,
      answer: {
        path: /^\/api\/network\/runner-checks$/,
        json: async (get, path) => ((await get(path)) as { runnerId: string }[]).map((c) => ({
          ...c, mode: "undecided", decidedAt: null, supported: true, strict: false, expectedIpv4: "", expectedIpv6: "", state: "unknown", code: "",
          routes: [{ clis: ["claude", "codex"], ipv4: "203.0.113.10", ipv6: "", ipv6Open: false, confirmIpv6: "", code: "", verdict: "" }], checkedAt: "2026-12-01T08:59:00Z",
        })),
      },
    },
    crop: (page, t) => page.locator(".card").filter({ has: page.getByRole("heading", { name: t("egressCheck.title") }) }).last(),
    marks: [button("egressCheck.confirm"), at("egressCheck.manual", (s, t) => s.getByText(t("egressCheck.manual"), { exact: true })), choice("egressCheck.skip")],
  },
  {
    // A machine without Claude Code, with Codex ready.
    key: "runner-clis",
    screen: {
      path: (ids) => `/machines/${ids.runner}`,
      answer: {
        path: /^\/api\/runners\/[^/]+$/,
        json: async (get, path) => {
          const r = (await get(path)) as { clis: { name: string }[] };
          const missing = { installed: false, version: "", login: "unknown", signIn: null, outsidePath: false, managed: false, installable: true, install: { exact: true, command: "ai-runner cli-install claude" } };
          return { ...r, cliInstall: null, clis: r.clis.map((c) => (c.name === "claude" ? { ...c, ...missing } : c)) };
        },
      },
    },
    crop: (page, t) => page.locator(".card").filter({ has: page.getByRole("heading", { name: t("cliSetup.title") }) }).last(),
    marks: [
      at("cliSetup.state_missing", (s, t) => s.getByText(t("cliSetup.state_missing"), { exact: true })),
      button("cliSetup.install"),
      at("cliSetup.orByHand", (s, t) => s.locator("summary").filter({ hasText: t("cliSetup.orByHand").replace("{{name}}", "Claude Code") })),
    ],
  },

  // Network
  {
    key: "network-profile",
    screen: { path: () => "/network" },
    act: async (page, t) => {
      await page.getByRole("button", { name: t("network.newProfile") }).click();
      await page.getByLabel(t("network.name"), { exact: true }).fill("Office proxy");
      await page.getByLabel(t("network.proxyUrl")).fill("http://kindevai@proxy.example.com:3128");
      await page.getByLabel(t("network.enforcement")).selectOption("monitor");
      await page.getByLabel(t("network.expectedIpv4")).fill("203.0.113.10");
    },
    crop: dialog,
    marks: [field("network.name"), field("network.enforcement"), field("network.proxyUrl"), field("network.password"), field("network.expectedIpv4"), button("network.save")],
  },
  {
    key: "network-assign",
    screen: withProfile,
    crop: region("network.assignments"),
    marks: [at("network.level_system", (s, t) => s.getByText(t("network.level_system"), { exact: true })), button("network.addRule")],
  },
  {
    key: "network-test",
    screen: withProfile,
    crop: region("network.test"),
    marks: [field("network.testRunner"), button("network.runTest"), at("network.observedIp", (s, t) => s.getByText(t("network.observedIp")))],
  },

  // The first project
  {
    key: "project-new",
    screen: { path: () => "/projects" },
    act: async (page, t) => {
      await page.getByRole("button", { name: t("projects.new") }).click();
      await page.getByLabel(t("projects.name"), { exact: true }).fill("Online shop");
    },
    crop: (page, t) => page.locator("form").filter({ has: page.getByLabel(t("projects.slug")) }),
    marks: [field("projects.name"), field("projects.slug"), button("projects.create")],
  },
  {
    key: "repository-add",
    screen: { path: (ids) => `/projects/${ids.project}/repositories` },
    act: async (page, t) => {
      await page.getByRole("button", { name: t("integrations.addRepositories"), exact: true }).click();
      await page.getByRole("dialog").getByRole("checkbox", { disabled: false }).first().check();
    },
    crop: dialog,
    marks: [at("repositories.fromGithub", (s) => s.getByRole("checkbox", { disabled: false }).first()), field("integrations.integrationBranch"), button("integrations.addRepository")],
  },
  {
    key: "repository-list",
    screen: { path: (ids) => `/projects/${ids.project}/repositories` },
    // KIN-542: the project's chat stands in the right panel and narrows the centre to the card layout; the table needs the room.
    act: async (page, t) => {
      const toggle = page.getByRole("button", { name: t("workbench.toggleRight") });
      if ((await toggle.getAttribute("aria-pressed")) === "true") await toggle.click();
    },
    crop: (page, t) => page.getByRole("region", { name: t("integrations.repositories"), exact: true }).getByRole("table"),
    marks: [labelled("repositories.edit"), at("ui.details", (s) => s.locator(".details-toggle").first())],
  },
  {
    key: "repository-command",
    screen: { path: (ids) => `/projects/${ids.project}/repositories` },
    act: async (page, t) => page.getByRole("button").filter({ hasText: t("repositories.edit") }).first().click(),
    crop: dialog,
    marks: [field("integrations.testCommand"), button("integrations.saveBranch")],
  },

  // Where tasks come from
  {
    key: "tracker-source",
    screen: { path: (ids) => `/projects/${ids.project}/tracker` },
    crop: region("trackerSettings.title"),
    height: 420,
    marks: [at("trackerSettings.local", (s, t) => s.getByRole("heading", { name: t("trackerSettings.local") })), button("trackerSettings.switchTo_youtrack")],
  },
  {
    key: "youtrack-connect",
    screen: visual("integrations-github-new"),
    act: async (page, t) => {
      await page.getByRole("button", { name: t("integrations.setUpNamed").replace("{{name}}", "YouTrack") }).click();
      await page.getByLabel(t("integrations.baseUrl")).fill("https://yourcompany.youtrack.cloud");
    },
    crop: dialog,
    marks: [field("integrations.baseUrl"), field("integrations.token"), button("integrations.save")],
  },
  {
    key: "youtrack-project",
    screen: { path: (ids) => `/projects/${ids.project}/repositories`, answers: {
      "/api/integrations": { youtrack, github: null },
      "/api/integrations/youtrack/projects": youtrackProjects,
    }, write: { method: "POST", path: "/api/integrations/youtrack/projects/refresh", status: 202, json: youtrackProjects } },
    act: async (page, t) => {
      await page.getByRole("button", { name: t("integrations.changeYoutrackProject") }).click();
      await page.getByRole("radio", { name: "SHOP" }).check();
    },
    crop: dialog,
    marks: [at("integrations.youtrackProject", (s) => s.getByRole("radio", { name: "SHOP" })), button("integrations.youtrackRefresh"), button("integrations.saveYoutrackProject")],
  },

  // How far the agent goes alone
  {
    key: "project-autonomy",
    screen: visual("project-autonomy"),
    crop: region("autonomy.title"),
    marks: [button("autonomy.change"), button("autonomy.pause")],
  },
  {
    key: "project-autonomy-change",
    screen: visual("project-autonomy"),
    act: async (page, t) => {
      await page.getByRole("button", { name: t("autonomy.change"), exact: true }).click();
      await page.getByRole("radio", { name: t("autonomy.level_full") }).check();
    },
    crop: dialog,
    marks: [choice("autonomy.level_full"), button("autonomy.save")],
  },

  // The first task
  {
    key: "board",
    screen: visual("board"),
    height: 800,
    marks: [menu("nav.board"), at("board.addCard", (s, t) => s.getByRole("button", { name: start(t("board.addCard")) }))],
  },
  {
    // KIN-369
    key: "card-new",
    screen: visual("board"),
    act: async (page, t) => {
      await page.getByRole("button", { name: start(t("board.addCard")) }).first().click();
      const form = page.getByRole("dialog");
      await form.locator("input[type=file]").setInputFiles({ name: "receipt-mockup.txt", mimeType: "text/plain", buffer: Buffer.alloc(48_000, "x") });
      await form.getByRole("textbox", { name: t("request.text"), exact: true }).fill(card.text);
      await form.getByLabel(t("tasks.taskTitle"), { exact: true }).fill(card.title);
    },
    crop: dialog,
    marks: [field("tasks.taskTitle"), at("request.text", (s, t) => s.getByRole("textbox", { name: t("request.text"), exact: true })), at("planDiscussion.attachments.add", (s) => s.locator(".attachment-button")), button("board.create")],
  },
  {
    key: "youtrack-board",
    screen: visual("youtrack-board"),
    height: 860,
    marks: [choice("youtrackIssues.view_board"), button("youtrackIssues.refresh"), button("youtrackIssues.hideMembers")],
  },
  {
    key: "youtrack-run",
    screen: visual("youtrack-run"),
    act: async (page, t) => page.getByRole("button", { name: t("youtrackIssues.run_run") }).click(),
    crop: dialog,
    marks: [field("tasks.startRepository"), choice("youtrackIssues.toolDefault"),
      at("youtrackIssues.run_run", (s, t) => s.locator("dialog").getByRole("button", { name: t("youtrackIssues.run_run"), exact: true }))],
  },
  {
    key: "card-edit",
    screen: visual("issue"),
    act: async (page, t) => {
      await page.getByRole("button", { name: t("issue.edit") }).click();
      await page.getByRole("textbox", { name: t("issue.descriptionLabel"), exact: true }).fill(card.text);
      await page.getByLabel(t("issue.titleLabel"), { exact: true }).fill(card.title);
    },
    crop: (page, t) => page.locator("form").filter({ has: page.getByRole("textbox", { name: t("issue.descriptionLabel"), exact: true }) }),
    marks: [field("issue.titleLabel"), at("issue.descriptionLabel", (s, t) => s.getByRole("textbox", { name: t("issue.descriptionLabel"), exact: true })), button("issue.save")],
  },
  { key: "card-run", screen: { path: () => "/issues/PAY-2" }, crop: region("issue.agentPanel"), marks: [button("issue.run")] },
  { key: "approvals", screen: { path: () => "/approvals" }, height: 640, marks: [menu("nav.inbox"), at("approvals.scope_execute", (s, t) => s.locator(".inbox-entry").filter({ hasText: t("approvals.scope_execute") }).first())] },
  {
    key: "approval",
    screen: { path: () => "/approvals" },
    act: async (page, t) => {
      await page.getByRole("link", { name: `(${t("approvals.scope_execute")}: Encrypt card fingerprints at rest)` }).click();
      await page.getByRole("button", { name: start(visibleName(t("approvals.approve"))) }).waitFor();
    },
    crop: (page, t) => page.getByRole("region", { name: start(visibleName(t("approvals.subject_plan"))) }),
    marks: [button("approvals.approve"), button("approvals.ask"), at("approvals.rejectShort", (s, t) => s.getByRole("button", { name: start(t("approvals.rejectShort")) }))],
  },
  {
    key: "task-done",
    screen: { path: () => "/" },
    act: async (page, t) => {
      await page.goto("/tasks?state=all");
      await page.getByRole("link", { name: "Save cards for returning customers" }).first().click();
      await page.getByRole("heading", { name: t("tasks.doneTitle") }).waitFor(); // KIN-396: the task without code
    },
    crop: main,
    height: 900,
  },

  // What waits
  {
    key: "blockers",
    screen: { path: () => "/blockers" },
    height: 820,
    marks: [menu("nav.inbox"), choice("blockers.scopeMine"), at("blockers.decide", (s, t) => s.getByRole("link", { name: start(t("blockers.decide")) }).first())],
  },
  { key: "queues", screen: { path: () => "/queues" }, crop: main, height: 900 },

  // GitHub Actions runners
  { key: "deploy-server", screen: deploy, act: (page, t) => wizard(page, t, 1), crop: stepCard, height: 470, marks: [field("ghDeploy.server"), link("ghDeploy.editBudget")] },
  { key: "deploy-repository", screen: deploy, act: (page, t) => wizard(page, t, 2), crop: stepCard, marks: [at("ghDeploy.repository", (s) => s.getByText("acme-payments/checkout-web").first()), button("ghDeploy.next")] },
  { key: "deploy-size", screen: deploy, act: (page, t) => wizard(page, t, 3), crop: stepCard, marks: [field("ghDeploy.count"), field("ghDeploy.cpu"), field("ghDeploy.memory"), button("ghDeploy.next")] },
  { key: "deploy-plan", screen: deploy, act: (page, t) => wizard(page, t, 4), crop: (page, t) => page.locator(".card").filter({ has: page.getByRole("button", { name: t("ghDeploy.copyRunsOn") }) }).last(), marks: [button("ghDeploy.copyRunsOn"), button("ghDeploy.deploy_one")] },
  { key: "server-budget", screen: visual("server-policy"), crop: region("ghPolicy.budgetTitle"), marks: [field("ghPolicy.f_budgetCpu"), field("ghPolicy.f_budgetMemory")] },
  {
    key: "server-schedule",
    screen: visual("server-policy"),
    act: async (page, t) => page.getByRole("radio", { name: t("ghPolicy.onSchedule") }).check(),
    crop: region("ghPolicy.scheduleTitle"),
    marks: [choice("ghPolicy.onSchedule"), button("ghPolicy.save")],
  },

  // Telegram
  {
    key: "telegram-settings",
    screen: { path: () => "/settings/telegram" },
    act: async (page, t) => {
      await page.getByLabel(t("telegram.botUsername")).fill("acme_kindevai_bot");
      await page.getByLabel(t("telegram.appShortName")).fill("panel");
    },
    crop: (page, t) => page.locator("form").filter({ has: page.getByLabel(t("telegram.botUsername")) }),
    marks: [field("telegram.botUsername"), field("telegram.appShortName"), field("telegram.botToken"), button("telegram.saveSettings")],
  },
  {
    key: "telegram-link",
    screen: { path: () => "/account/security", answers: { "/api/telegram/link": { configured: true, identity: null, request: null } } },
    crop: (page) => page.locator("section").filter({ has: page.locator("#tg-section") }).last(),
    marks: [button("telegram.startLink")],
  },
  { key: "notifications", screen: { path: () => "/account/notifications" }, crop: (page, t) => page.locator("form").filter({ has: page.getByRole("button", { name: t("notifications.save") }) }), marks: [button("notifications.save")] },

  // Updating
  {
    key: "server-update",
    screen: {
      path: (ids) => `/machines/${ids.runner}`,
      answer: {
        path: /^\/api\/runners\/[^/]+$/,
        json: async (get, path) => {
          const r = (await get(path)) as { capabilities: object };
          return { ...r, agentVersion: "v1.3.0", agentStatus: "outdated", controlPlaneVersion: "v1.4.0", capabilities: { ...r.capabilities, commands: ["agent.update"] } };
        },
      },
    },
    crop: region("servers.agentCardTitle"),
    marks: [button("servers.updateAgent")],
  },
  { key: "alerts", screen: { path: () => "/alerts" }, crop: main, height: 640 },
];
