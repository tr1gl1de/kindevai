// KIN-589: the App may work without Administration; the pages of GitHub runners say what is missing and how to grant it.
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { GitHubApp, GitHubInstallation, Me } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";
import { appPermissionsURL } from "./appPermissionsURL";

const at = "2026-12-12T10:00:00Z";
const on = (account: string, over: Partial<GitHubInstallation> = {}): GitHubInstallation => ({
  account, url: `https://github.com/organizations/${account}/settings/installations/7`, suspended: false, missing: [], runners: false, ...over,
});
const app = (...installations: GitHubInstallation[]): GitHubApp => ({
  appId: 42, slug: "kindevai-x", privateKey: { set: true, updatedAt: at }, webhookSecret: { set: true, updatedAt: at }, updatedAt: at,
  check: { status: "ok", requestedAt: at, checkedAt: at }, webhookPath: "/api/webhooks/github", events: { status: "none" }, installations,
} as unknown as GitHubApp);

function serve(github: GitHubApp | null, me: Me = owner) {
  const checks: number[] = [];
  server.use(
    http.get("/api/auth/me", () => json(me)),
    http.get("/api/runners", () => json([])),
    http.get("/api/ghrunners", () => json({ runners: [] })),
    http.get("/api/integrations", () => json({ youtrack: null, github })),
    http.post("/api/integrations/github/check", () => {
      checks.push(1);
      return json(github, 202);
    }),
  );
  return checks;
}
const title = "GitHub does not let Kindevai register GitHub runners";

describe("the permission of GitHub runners (KIN-589)", () => {
  it("says on the runners page where it is missing, that the rest works, and the steps on GitHub", async () => {
    const checks = serve(app(on("acme"), on("beta", { runners: true })));
    const { container } = await renderApp("/github-runners");
    const notice = await screen.findByRole("region", { name: title });
    expect(notice).toHaveTextContent(/no Administration permission in: acme\. .*everything else works/);
    const steps = within(notice).getAllByRole("listitem");
    expect(steps).toHaveLength(3);
    expect(steps[0]).toHaveTextContent(/Administration to Read and write, and click Save changes/);
    expect(steps[1]).toHaveTextContent(/until the owner of the account accepts it/);
    expect(within(notice).getByRole("link", { name: "Open the installation: acme" })).toHaveAttribute("href", "https://github.com/organizations/acme/settings/installations/7");
    await userEvent.setup().click(within(notice).getByRole("button", { name: "Check again" }));
    await waitFor(() => expect(checks).toHaveLength(1));
    await expectAccessible(container);
  });

  it.each([
    ["granted", app(on("acme", { runners: true }))],
    ["suspended, which is said elsewhere", app(on("acme", { suspended: true }))],
    ["no App", null],
  ])("says nothing when there is nothing to grant: %s", async (_, github) => {
    serve(github);
    await renderApp("/github-runners");
    await screen.findByRole("heading", { level: 1, name: "GitHub runners" });
    await waitFor(() => expect(screen.queryByRole("status", { name: /loading/i })).not.toBeInTheDocument());
    expect(screen.queryByRole("region", { name: title })).not.toBeInTheDocument();
  });

  it("speaks Russian", async () => {
    serve(app(on("acme")));
    await renderApp("/github-runners", "ru");
    expect(await screen.findByRole("region", { name: "GitHub не разрешает Kindevai регистрировать раннеры GitHub" })).toHaveTextContent(/всё остальное работает/);
  });

  it("knows the App's page on GitHub only when one account has it", () => {
    expect(appPermissionsURL(app(on("acme")))).toBe("https://github.com/organizations/acme/settings/apps/kindevai-x/permissions");
    expect(appPermissionsURL(app(on("me", { url: "https://github.com/settings/installations/9" })))).toBe("https://github.com/settings/apps/kindevai-x/permissions");
    expect(appPermissionsURL(app(on("acme"), on("beta")))).toBeUndefined();
    expect(appPermissionsURL(app(on("acme", { url: "javascript:alert(1)" })))).toBeUndefined();
    expect(appPermissionsURL(app())).toBeUndefined();
  });
});
