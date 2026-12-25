import { act, screen, waitFor, within } from "@testing-library/react";
import { http } from "msw";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ConnectionCheck, GitHubApp, Overview, TelegramSettings, YouTrackConnection } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { openOverviewBlocks } from "../../test/overviewBlocks";
import { expectAccessible, renderApp } from "../../test/render";

// KIN-273: the owner once added integrations and did not find them on the main screen. Each one's real state is here.

const trend = { current: 1, previous: 1 };
const overview: Overview = {
  period: "7d", from: "2026-12-01T00:00:00Z", to: "2026-12-07T15:00:00Z", projects: 1, tasksCompleted: trend, prsMerged: trend, agentSeconds: trend,
  leadTimeSeconds: { current: null, previous: null }, approvalsWaiting: 0, openAlerts: 0, runners: { online: 0, total: 0 }, tasksByState: [],
  agentSecondsByDay: [{ day: "2026-12-07", seconds: 0 }], activity: [],
};
const secret = { set: true, updatedAt: null };
const check = (status: ConnectionCheck["status"]): ConnectionCheck => ({ status, requestedAt: null, checkedAt: "2026-12-07T14:00:00Z" });
const youtrack = (status: ConnectionCheck["status"] = "ok"): YouTrackConnection =>
  ({ baseUrl: "https://acme.youtrack.cloud", token: secret, updatedAt: "2026-12-01T00:00:00Z", check: check(status) });
const github = (status: ConnectionCheck["status"] = "ok", more: Partial<GitHubApp> = {}): GitHubApp => ({
  appId: 1, privateKey: secret, webhookSecret: secret, updatedAt: "2026-12-01T00:00:00Z", check: check(status), lastDeliveryAt: null, slug: "acme-kindevai",
  installations: [{ account: "acme", suspended: false, missing: [], runners: true }] as unknown as GitHubApp["installations"], ...more,
});
const bot: TelegramSettings = { configured: true, botUsername: "acme_bot", appShortName: "app", tokenSet: true, updatedAt: null };

function installation({ yt = null, gh = null, tg, usesYouTrack = true, projects = 1 }: {
  yt?: YouTrackConnection | null; gh?: GitHubApp | null; tg?: TelegramSettings; usesYouTrack?: boolean; projects?: number;
} = {}) {
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/overview", () => json({ ...overview, projects })),
    http.get("/api/setup/guide", () => json({ dismissed: true, dismissedAt: null, hasRepository: true, usesYouTrack, publicUrl: "" })),
    http.get("/api/integrations", () => json({ youtrack: yt, github: gh })),
  );
  if (tg) server.use(http.get("/api/telegram/settings", () => json(tg)));
}

/** The card, with the folded part of the Overview it stands in opened (KIN-486). */
const card = async (name = "Integrations") => {
  const found = await screen.findByRole("region", { name });
  const fold = found.closest("details");
  if (fold) fold.open = true;
  return found;
};
const ATTENTION = "Integrations need attention";
const row = (c: HTMLElement, name: string) => within(c).getByText(name).closest("li")!;

beforeEach(() => openOverviewBlocks(owner.id)); // KIN-643: the healthy ones stand in a folded block

describe("integrations on the overview", () => {
  it("shows every connected integration with what it is connected to", async () => {
    installation({ yt: youtrack(), gh: github(), tg: bot });
    const { container } = await renderApp("/");
    const c = await card();
    await waitFor(() => expect(c).toBeVisible());
    expect(row(c, "YouTrack")).toHaveTextContent("YouTrack acme.youtrack.cloudConnected");
    expect(row(c, "GitHub")).toHaveTextContent("GitHub acme-kindevaiConnected");
    expect(row(c, "Telegram bot")).toHaveTextContent("Telegram bot @acme_botSet up");
    expect(c).not.toHaveClass("warn");
    expect(within(c).getByRole("link", { name: "Manage integrations" })).toHaveAttribute("href", "/integrations");
    await expectAccessible(container);
  });

  it("shows an integration added elsewhere within a minute, without a reload", async () => {
    vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
    try {
      installation();
      await renderApp("/");
      const c = await card();
      expect(row(c, "GitHub")).toHaveTextContent("Not set up");
      installation({ gh: github(), tg: bot });
      await act(() => vi.advanceTimersByTimeAsync(60_000));
      await waitFor(() => expect(row(c, "GitHub")).toHaveTextContent("Connected"));
      await waitFor(() => expect(row(c, "Telegram bot")).toHaveTextContent("Set up"));
    } finally {
      vi.useRealTimers();
    }
  });

  it("says so when a later look fails: the last state may not be the real one", async () => {
    installation({ yt: youtrack(), gh: github(), tg: bot });
    const { client } = await renderApp("/");
    expect(row(await card(), "GitHub")).toHaveTextContent("Connected");
    server.use(http.get("/api/integrations", () => apiError(500, "internal")));
    await act(() => client.refetchQueries({ queryKey: ["integrations"] }));
    expect(await within(await card(ATTENTION)).findByRole("alert")).toHaveTextContent(/This may be out of date/);
  });

  it("does not guess about YouTrack when the setup state could not be read", async () => {
    installation({ gh: github(), tg: bot });
    server.use(http.get("/api/setup/guide", () => apiError(500, "internal")));
    await renderApp("/");
    const c = await card(ATTENTION);
    await waitFor(() => expect(row(c, "YouTrack")).toHaveTextContent("Could not load"));
    expect(c).not.toHaveClass("warn");
  });

  it.each([
    ["en", "pending", {}, "Checking…", "info"],
    ["en", "none", {}, "Not checked yet", "neutral"],
    ["en", "failed", {}, "Check failed", "danger"],
    ["ru", "failed", {}, "Проверка не прошла", "danger"],
    ["en", "ok", { installations: [] }, "Access incomplete", "warning"],
    ["ru", "ok", { installations: [{ account: "acme", suspended: true, missing: [], runners: true }] }, "Не все доступы", "warning"],
    ["en", "ok", { installations: null }, "Connected", "success"],
  ] as const)("does not call saved settings a connection (%s, check %s, %o): %s", async (lng, status, more, text, tone) => {
    installation({ gh: github(status, more as unknown as Partial<GitHubApp>) });
    await renderApp("/", lng);
    const calm = lng === "ru" ? "Интеграции" : "Integrations";
    const wrong = lng === "ru" ? "Интеграции требуют внимания" : ATTENTION;
    const c = await card(tone === "danger" || tone === "warning" ? wrong : calm);
    expect(within(row(c, "GitHub")).getByText(text)).toHaveClass(`tone-${tone}`);
  });

  it("puts a failed connection into what waits for the Owner", async () => {
    installation({ yt: youtrack("failed"), gh: github() });
    await renderApp("/");
    const waiting = await screen.findByRole("region", { name: "Waiting for you · 1" }); // KIN-359: the number counts this row too
    expect(within(waiting).getByRole("listitem")).toHaveTextContent(/^YouTrackCheck failed · /);
    expect(within(waiting).getByRole("link", { name: "Open: YouTrack" })).toHaveAttribute("href", "/integrations");
  });

  it("keeps the state of the others when one could not be read, and says so", async () => {
    installation({ yt: youtrack(), gh: github() });
    server.use(http.get("/api/telegram/settings", () => apiError(500, "internal")));
    await renderApp("/");
    const c = await card(ATTENTION);
    expect(await within(c).findByRole("alert")).toHaveTextContent(/went wrong on the server/i);
    expect(row(c, "Telegram bot")).toHaveTextContent("Could not load");
    expect(row(await card(), "GitHub")).toHaveTextContent("Connected");
    expect(within(c).getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });

  it("is there on an installation without projects too", async () => {
    installation({ gh: github(), projects: 0 });
    await renderApp("/");
    await screen.findByRole("region", { name: "No projects yet" });
    expect(row(await card(), "GitHub")).toHaveTextContent("Connected");
  });

  it("links what is missing to the setup guide", async () => {
    installation({ yt: youtrack() });
    await renderApp("/");
    const c = await card();
    expect(row(c, "GitHub")).toHaveTextContent("Not set up");
    expect(row(c, "Telegram bot")).toHaveTextContent("Not set up");
    expect(within(c).getByRole("link", { name: "Finish the step-by-step setup" })).toHaveAttribute("href", "/setup");
  });

  // KIN-268: YouTrack is optional while every project uses the built-in board.
  it.each([
    ["en", false, "Not used", "neutral", "Manage integrations", "page-section section-fold integrations-card"],
    ["ru", false, "Не используется", "neutral", "Управлять интеграциями", "page-section section-fold integrations-card"],
    ["en", true, "Not set up", "warning", "Manage integrations", "page-section section-fold integrations-card"],
  ] as const)("shows a missing YouTrack (%s, a project on YouTrack: %s) as %s", async (lng, usesYouTrack, text, tone, link, classes) => {
    installation({ gh: github(), tg: bot, usesYouTrack });
    await renderApp("/", lng);
    const c = await card(lng === "ru" ? "Интеграции" : "Integrations");
    expect(within(row(c, "YouTrack")).getByText(text)).toHaveClass(`tone-${tone}`);
    expect(c).toHaveClass(classes, { exact: true });
    // The setup guide has no YouTrack step: its link would be a dead end here.
    expect(within(c).getByRole("link", { name: link })).toHaveAttribute("href", "/integrations");
  });

  it.each([["en", "Integrations", "Demo"], ["ru", "Интеграции", "Демо"]] as const)(
    "labels the demo's integrations as demo, never 'Not set up' (%s, KIN-183)", async (lng, title, demo) => {
      installation();
      server.use(http.get("/api/health", () => json({ status: "ok", version: "test", demo: true })));
      await renderApp("/", lng);
      const c = await card(title);
      for (const name of ["YouTrack", "GitHub", lng === "ru" ? "Telegram-бот" : "Telegram bot"]) {
        await waitFor(() => expect(row(c, name)).toHaveTextContent(demo));
      }
      expect(c).not.toHaveTextContent(/Not set up|Finish|Не настроено/);
      expect(within(c).getByRole("link")).toHaveAttribute("href", "/integrations");
    });
});

// KIN-486: the fold holds only what is healthy; what needs the Owner stands outside it, with its action.
describe("integrations that need attention", () => {
  const folded = (el: HTMLElement) => el.closest(".section-fold") !== null;
  const attention = (name = "Integrations need attention") => screen.findByRole("region", { name });

  it.each([
    ["failed", { gh: github("failed") }, "GitHub", "Check failed"],
    ["suspended", { gh: github("ok", { installations: [{ account: "acme", suspended: true, missing: [], runners: true }] as unknown as GitHubApp["installations"] }) }, "GitHub", "Access incomplete"],
    ["incomplete", { gh: github("ok", { installations: [] }) }, "GitHub", "Access incomplete"],
  ] as const)("stands a %s row outside the fold, with its action", async (_, more, name, text) => {
    installation({ ...more, yt: youtrack(), tg: bot });
    await renderApp("/");
    const c = await attention();
    expect(folded(c)).toBe(false);
    expect(row(c, name)).toHaveTextContent(text);
    expect(within(c).queryByText("YouTrack")).not.toBeInTheDocument();
    expect(within(c).getByRole("link", { name: "Manage integrations" })).toHaveAttribute("href", "/integrations");
    const healthy = screen.getByRole("region", { name: "Integrations", hidden: true });
    expect(folded(healthy)).toBe(true);
    expect(within(healthy).queryByText(name)).not.toBeInTheDocument();
  });

  it("stands a row it cannot know, and a load that failed, outside the fold", async () => {
    installation({ gh: github(), tg: bot });
    server.use(http.get("/api/setup/guide", () => apiError(500, "internal")));
    await renderApp("/");
    const c = await attention();
    expect(folded(c)).toBe(false);
    expect(row(c, "YouTrack")).toHaveTextContent("Could not load");
    expect(within(c).getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });

  it("has nothing outside when all are healthy", async () => {
    installation({ yt: youtrack(), gh: github(), tg: bot });
    await renderApp("/");
    await screen.findByRole("region", { name: "Integrations", hidden: true });
    expect(screen.queryByRole("region", { name: "Integrations need attention" })).not.toBeInTheDocument();
  });
});
