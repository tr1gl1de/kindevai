import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent, { type UserEvent } from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { GitHubApp, GitHubManifest, Project } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, fill, renderApp } from "../../test/render";
import * as leave from "./leave";

const project: Project = { id: "p1", slug: "web", name: "Web", myRole: "owner", createdAt: "2026-12-01T10:00:00Z" };

function app(over: Partial<GitHubApp> = {}): GitHubApp {
  return {
    appId: 42, privateKey: { set: true, updatedAt: null }, webhookSecret: { set: true, updatedAt: null }, updatedAt: "2026-12-12T10:00:00Z",
    check: { status: "ok", detail: "kindevai-x", requestedAt: null, checkedAt: null }, lastDeliveryAt: null, slug: "kindevai-x", installations: null, ...over,
  };
}
const flow = (over: Partial<NonNullable<GitHubManifest["flow"]>>): GitHubManifest["flow"] => ({
  id: "f1", status: "open", administration: true, webhook: true, expiresAt: "2026-12-12T11:00:00Z", ...over,
});
const stepUpBody = { error: "step_up_required", message: "confirm", scope: "github_app:connect", methods: ["password"] };

/** An Owner's installation; the returned state can change during a test. */
function installation(init: { github?: GitHubApp | null; manifest?: Partial<GitHubManifest> } = {}) {
  const state = {
    github: init.github ?? null,
    manifest: { available: true, webhook: true, flow: null, ...init.manifest } as GitHubManifest,
  };
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([project])),
    http.get("/api/integrations", () => json({ youtrack: null, github: state.github })),
    http.get("/api/integrations/github/manifest", () => json(state.manifest)),
  );
  return state;
}

const github = () => screen.findByRole("region", { name: "GitHub" });
/** KIN-279: the one-click form opens from the card. */
async function openConnect(user: UserEvent) {
  await user.click(within(await github()).getByRole("button", { name: "Connect GitHub" }));
  return within(screen.getByRole("dialog", { name: "Connect GitHub" })).getByRole("form", { name: "One-click connection" });
}

describe("one-click GitHub App (KIN-280)", () => {
  let leaveTo: ReturnType<typeof vi.spyOn>;
  beforeEach(() => {
    window.sessionStorage.clear();
    leaveTo = vi.spyOn(leave, "leaveTo").mockImplementation(() => {});
    return () => vi.restoreAllMocks();
  });

  it("creates the App for an organisation after a step-up and hands over to GitHub", async () => {
    installation();
    const bodies: unknown[] = [];
    let confirmed = false;
    server.use(
      http.post("/api/integrations/github/manifest", async ({ request }) => {
        bodies.push(await request.json());
        return confirmed ? json({ path: "/api/integrations/github/manifest/f1/go" }, 201) : HttpResponse.json(stepUpBody, { status: 403 });
      }),
      http.post("/api/auth/step-up", () => {
        confirmed = true;
        return json({ status: "granted", scope: "github_app:connect", method: "password", expiresAt: "2026-12-12T11:00:00Z" });
      }),
    );
    await renderApp("/integrations");
    const user = userEvent.setup();
    const form = await openConnect(user);
    const admin = within(form).getByRole("checkbox", { name: /Administration: read and write/ });
    // KIN-589: only GitHub runners need it, so nobody grants it unasked; the hint says what is lost and how to add it.
    expect(admin).not.toBeChecked();
    expect(admin).toHaveAccessibleDescription(/GitHub runners only; it also covers repository settings\. Agents never receive it\./);
    expect(within(form).getByText(/GitHub runners on your machines do not work, everything else does\. You can add the permission later/)).not.toBeVisible(); // KIN-683: folded
    await expectAccessible(form);

    await user.click(within(form).getByRole("radio", { name: "An organisation" }));
    await user.click(within(form).getByRole("button", { name: "Connect GitHub" }));
    expect(within(form).getByLabelText("Organisation name on GitHub")).toHaveFocus();
    expect(bodies).toEqual([]);
    await fill(user, within(form).getByLabelText("Organisation name on GitHub"), "acme");
    await user.click(within(form).getByRole("button", { name: "Connect GitHub" }));

    const dialog = await screen.findByRole("alertdialog");
    await fill(user, within(dialog).getByLabelText(/password/i), "owner password");
    await user.click(within(dialog).getByRole("button", { name: /confirm/i }));
    await waitFor(() => expect(leaveTo).toHaveBeenCalledWith("/api/integrations/github/manifest/f1/go?lang=en"));
    const want = { organization: "acme", administration: false, webhook: true, replaceAppId: 0 };
    expect(bodies).toEqual([want, want]);
  });

  it.each([
    [false, false],
    [true, true],
  ])("asks for Administration again only if the replaced App has it: %s (KIN-589)", async (runners, want) => {
    installation({ github: app({ installations: [{ account: "acme", suspended: false, missing: [], runners }] }) });
    const bodies: { administration: boolean }[] = [];
    server.use(
      http.post("/api/integrations/github/manifest", async ({ request }) => {
        bodies.push((await request.json()) as { administration: boolean });
        return json({ path: "/api/integrations/github/manifest/f1/go" }, 201);
      }),
    );
    await renderApp("/integrations");
    const user = userEvent.setup();
    await user.click(within(await github()).getByRole("button", { name: "More actions: GitHub" }));
    await user.click(screen.getByRole("menuitem", { name: "Replace with a new App" }));
    await user.click(screen.getByRole("button", { name: "Create a new App" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Continue to GitHub" }));
    await waitFor(() => expect(bodies.map((b) => b.administration)).toEqual([want]));
  });

  it("sends Administration when the Owner ticks it (KIN-589)", async () => {
    installation();
    const bodies: { administration: boolean }[] = [];
    server.use(
      http.post("/api/integrations/github/manifest", async ({ request }) => {
        bodies.push((await request.json()) as { administration: boolean });
        return json({ path: "/api/integrations/github/manifest/f1/go" }, 201);
      }),
    );
    await renderApp("/integrations");
    const user = userEvent.setup();
    const form = await openConnect(user);
    await user.click(within(form).getByRole("checkbox", { name: /Administration: read and write/ }));
    await user.click(within(form).getByRole("button", { name: "Connect GitHub" }));
    await waitFor(() => expect(bodies.map((b) => b.administration)).toEqual([true]));
  });

  it("says what works without a public address and keeps the manual way", async () => {
    installation({ manifest: { webhook: false } });
    await renderApp("/integrations");
    const user = userEvent.setup();
    const form = await openConnect(user);
    expect(within(form).getByText(/no public HTTPS address.*created without a webhook.*once a minute/)).toBeInTheDocument();
    expect(within(form).queryByRole("checkbox", { name: /webhook/ })).not.toBeInTheDocument();
    await user.keyboard("{Escape}");
    await user.click(within(await github()).getByRole("button", { name: "Connect by hand" }));
    expect(screen.getByLabelText("Private key")).toBeInTheDocument();
  });

  it.each([
    ["enterprise", /github\.com only/],
    ["demo", /does not connect to GitHub/],
  ] as const)("leads to the manual way when one click is not possible (%s)", async (reason, text) => {
    installation({ manifest: { available: false, reason } });
    await renderApp("/integrations");
    expect(await screen.findByText(text)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Connect GitHub" })).not.toBeInTheDocument();
    await userEvent.setup().click(screen.getByRole("button", { name: "Connect by hand" }));
    expect(screen.getByRole("dialog", { name: "Connect by hand" })).toBeVisible();
  });

  it("replaces a connected App only after explaining the consequences", async () => {
    installation({ github: app() });
    const bodies: { replaceAppId: number }[] = [];
    server.use(
      http.post("/api/integrations/github/manifest", async ({ request }) => {
        bodies.push((await request.json()) as { replaceAppId: number });
        return json({ path: "/api/integrations/github/manifest/f1/go" }, 201);
      }),
    );
    await renderApp("/integrations");
    const user = userEvent.setup();
    await user.click(within(await github()).getByRole("button", { name: "More actions: GitHub" }));
    await user.click(screen.getByRole("menuitem", { name: "Replace with a new App" }));
    await user.click(screen.getByRole("button", { name: "Create a new App" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Replace GitHub App 42?" });
    expect(dialog).toHaveTextContent(/new App then waits until you install it.*old App stays on GitHub/);
    expect(bodies).toEqual([]);
    await user.click(within(dialog).getByRole("button", { name: "Continue to GitHub" }));
    await waitFor(() => expect(leaveTo).toHaveBeenCalled());
    expect(bodies[0]!.replaceAppId).toBe(42);
  });

  it("takes the code out of the address, posts it once and shows the App that is not installed yet", async () => {
    const state = installation();
    const bodies: unknown[] = [];
    let polls = 0;
    server.use(
      http.post("/api/integrations/github/manifest/return", async ({ request }) => {
        bodies.push(await request.json());
        state.manifest = { ...state.manifest, flow: flow({ status: "exchanging" }) };
        return json(state.manifest, 202);
      }),
      http.get("/api/integrations/github/manifest", () => {
        if (state.manifest.flow?.status === "exchanging" && ++polls > 1) {
          state.manifest = { ...state.manifest, flow: flow({ status: "done" }) };
          state.github = app({ installations: [] });
        }
        return json(state.manifest);
      }),
    );
    await renderApp("/integrations/github/callback?code=c0de&state=st4te");
    expect(await screen.findByRole("heading", { level: 1, name: "Integrations" })).toBeInTheDocument();
    const install = await screen.findByRole("link", { name: "Install App" }, { timeout: 10_000 });
    expect(install).toHaveAttribute("href", "https://github.com/apps/kindevai-x/installations/new");
    expect(bodies).toEqual([{ code: "c0de", state: "st4te" }]);
  });

  it.each([
    ["?code=c0de&state=old", /does not belong to an open request/],
    ["", /no confirmation code/],
  ])("explains a refused return (%s)", async (query, text) => {
    installation();
    server.use(http.post("/api/integrations/github/manifest/return", () => apiError(409, "manifest_state")));
    const { container } = await renderApp(`/integrations/github/callback${query}`);
    expect(await screen.findByRole("alert")).toHaveTextContent(text);
    expect(screen.getByText(/already created the App, delete it there/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Back to Integrations" })).toHaveAttribute("href", "/integrations");
    await expectAccessible(container);
  });

  it.each([
    [flow({ status: "open" }), /have not come back yet/],
    [flow({ status: "failed", code: "expired" }), /not created within 30 minutes/],
    [flow({ status: "failed", code: "code_refused" }), /one-time code: it expired or was used/],
    [flow({ status: "failed", code: "app_changed" }), /Another GitHub App was connected meanwhile/],
    [flow({ status: "failed", code: "something_new" }), /could not be connected/],
  ])("says where an unfinished or failed attempt stands", async (f, text) => {
    const state = installation({ manifest: { flow: f } });
    server.use(
      http.delete("/api/integrations/github/manifest", () => {
        state.manifest = { ...state.manifest, flow: null };
        return new HttpResponse(null, { status: 204 });
      }),
    );
    await renderApp("/integrations");
    expect(await screen.findByText(text)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Connect GitHub" })).toBeInTheDocument(); // start again right here
    await userEvent.setup().click(screen.getByRole("button", { name: "Dismiss" }));
    await waitFor(() => expect(screen.queryByText(text)).not.toBeInTheDocument());
  });

  it("checks again when the Owner comes back from installing, then lists accounts and repositories", async () => {
    const state = installation({ github: app({ installations: [] }) });
    let checks = 0;
    server.use(
      http.post("/api/integrations/github/check", () => {
        checks++;
        state.github = app({
          installations: [
            { account: "acme", url: "https://github.com/settings/installations/7", suspended: false, missing: ["pull_requests"], runners: false },
            { account: "beta", suspended: true, missing: [], runners: true },
          ],
        });
        return json(state.github, 202);
      }),
      http.get("/api/github/repositories", () => json({ repositories: [{ id: 1, fullName: "acme/api", private: true, archived: false, syncedAt: "2026-12-12T10:00:00Z" }] })),
    );
    const { container } = await renderApp("/integrations");
    await screen.findByRole("link", { name: "Install App" });
    act(() => void document.dispatchEvent(new Event("visibilitychange")));
    const card = await screen.findByRole("region", { name: "Where the App is installed" });
    expect(card).toHaveClass("flat"); // a section of the GitHub section, no frame (KIN-683)
    expect(within(card).getByText(/Missing: Pull requests\. Open the installation/)).toBeInTheDocument();
    expect(within(card).getByRole("link", { name: "acme" })).toHaveAttribute("href", "https://github.com/settings/installations/7");
    expect(within(card).getByText(/GitHub runners do not work here.*Everything else works/)).toBeInTheDocument();
    expect(within(card).getByText("How to turn on GitHub runners")).toBeInTheDocument(); // KIN-589
    expect(within(card).getByText("Suspended")).toBeInTheDocument();
    expect(await within(card).findByText("acme/api")).toBeInTheDocument();
    act(() => void document.dispatchEvent(new Event("visibilitychange"))); // still something to do, but just checked
    expect(checks).toBe(1);
    await expectAccessible(container);
  });

  it("offers the App's repositories to a project", async () => {
    installation({ github: app() });
    server.use(
      http.get("/api/projects/p1", () => json(project)),
      http.get("/api/github/repositories", () => json({ repositories: [{ id: 1, fullName: "acme/api", private: true, archived: false, syncedAt: "2026-12-12T10:00:00Z" }] })),
    );
    await renderApp("/projects/p1/repositories");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Add repositories" }));
    expect(await screen.findByRole("checkbox", { name: "acme/api" })).toBeInTheDocument();
    expect(screen.queryByLabelText("Owner")).not.toBeInTheDocument(); // nothing to type
  });

  it("closes the form instead of offering to replace an App that another tab connected meanwhile", async () => {
    const state = installation();
    const { client } = await renderApp("/integrations");
    await openConnect(userEvent.setup());
    state.github = app();
    await act(() => client.invalidateQueries({ queryKey: ["integrations"] }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(screen.queryByRole("button", { name: "Create a new App" })).not.toBeInTheDocument();
  });

  it("folds where the App is installed while nothing is left to do there (KIN-279)", async () => {
    installation({ github: app({ installations: [{ account: "acme", suspended: false, missing: [], runners: true }] }) });
    server.use(http.get("/api/github/repositories", () => json({ repositories: [] })));
    await renderApp("/integrations");
    const section = await github();
    expect(within(section).getByText("Connected")).toBeInTheDocument();
    const fold = within(section).getByText("Where the App is installed").closest("summary")!;
    expect(fold).toHaveTextContent("acme");
    expect(fold.closest("details")).not.toHaveAttribute("open");
    expect(within(section).queryByRole("region", { name: "Where the App is installed" })).not.toBeInTheDocument();
  });

  it("keeps the one-click form on the setup guide's page", async () => {
    installation();
    server.use(http.get("/api/setup/guide", () => json({ dismissed: false, dismissedAt: null })));
    await renderApp("/setup");
    expect(await screen.findByRole("form", { name: "One-click connection" })).toBeInTheDocument();
    expect(screen.getByRole("form", { name: "GitHub App" })).toBeInTheDocument();
  });

  it("speaks Russian", async () => {
    installation();
    await renderApp("/integrations", "ru");
    await userEvent.setup().click(await screen.findByRole("button", { name: "Подключить GitHub" }));
    expect(screen.getByRole("form", { name: "Подключение в один клик" })).toBeInTheDocument();
    expect(screen.getByText("Подключить вручную")).toBeInTheDocument();
  });
});
