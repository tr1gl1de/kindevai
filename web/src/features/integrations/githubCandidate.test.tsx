import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { GitHubApp, GitHubCandidate, LosingRepository } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";

// KIN-613: a new App or key is tested beside the one in use.

const KEY = "-----BEGIN RSA PRIVATE KEY----- test -----END RSA PRIVATE KEY-----";
const at = "2026-12-12T10:00:00Z";

function app(over: Partial<GitHubApp> = {}): GitHubApp {
  return {
    appId: 42, privateKey: { set: true, updatedAt: null }, webhookSecret: { set: true, updatedAt: null }, updatedAt: at,
    check: { status: "ok", detail: "kindevai-x", requestedAt: null, checkedAt: null }, lastDeliveryAt: null, slug: "kindevai-x",
    installations: [{ account: "acme", suspended: false, missing: [], runners: true }], candidate: null, ...over,
  };
}
const candidate = (over: Partial<GitHubCandidate> = {}): GitHubCandidate => ({
  appId: 43, state: "testing", check: { status: "pending", requestedAt: at, checkedAt: null }, webhookSecret: true, losing: [], switching: false, changed: false, ...over,
});
const refused = (code: string, over: Partial<GitHubCandidate> = {}) =>
  candidate({ state: "refused", check: { status: "failed", code, requestedAt: at, checkedAt: at }, webhookSecret: false, ...over });
const losing: LosingRepository[] = [
  { fullName: "acme/api", project: "Alpha", reason: "not_installed" },
  { fullName: "acme/web", project: "Alpha", reason: "permission_missing", missing: ["pull_requests"] },
  { fullName: "acme/ci", reason: "runners" },
];
const waiting = (over: Partial<GitHubCandidate> = {}) =>
  candidate({ slug: "kindevai-new", state: "waiting", check: { status: "ok", requestedAt: at, checkedAt: at }, waitsUntil: "2026-12-13T10:00:00Z", losing, ...over });

function serve(github: GitHubApp) {
  const state = { github };
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([])),
    http.get("/api/integrations", () => json({ youtrack: null, github: state.github })),
    http.get("/api/integrations/github/manifest", () => json({ available: true, webhook: true, flow: null })),
    http.get("/api/github/repositories", () => json({ repositories: [] })),
  );
  return state;
}
const card = () => screen.findByRole("region", { name: "GitHub" });

describe("a new GitHub App or key (KIN-613)", () => {
  it("keeps the working App while the new key is tested, and says why GitHub refused it", async () => {
    const state = serve(app());
    let polls = 0;
    server.use(
      http.get("/api/integrations", () => {
        if (state.github.candidate?.state === "testing" && ++polls > 1) state.github = app({ candidate: refused("unauthorized", { appId: 42 }) });
        return json({ youtrack: null, github: state.github });
      }),
      http.put("/api/integrations/github", () => {
        state.github = app({ candidate: candidate({ appId: 42 }) });
        return json(state.github);
      }),
      http.post("/api/integrations/github/check", () => json(state.github, 202)),
    );
    const { container } = await renderApp("/integrations");
    const user = userEvent.setup();
    await user.click(within(await card()).getByRole("button", { name: "Set up GitHub" }));
    const dialog = screen.getByRole("dialog", { name: "Change the key or webhook secret by hand" });
    expect(within(dialog).getByText(/keeps the old one until GitHub accepts it/)).toBeInTheDocument();
    await fill(user, within(dialog).getByLabelText("Private key"), KEY);
    await user.click(within(dialog).getByRole("button", { name: "Save GitHub App" }));
    await expectStatus("GitHub is checking the new settings. Until then the old ones are used.");
    expect(within(await card()).getByText(/Testing the new key of App 42.*webhook secret takes effect together/)).toBeInTheDocument();
    expect(await screen.findByRole("heading", { name: "The new settings are not in use" }, { timeout: 10_000 })).toBeInTheDocument();
    expect(screen.getByText(/GitHub rejected the App credentials/)).toBeInTheDocument();
    expect(screen.getByText(/App 42 keeps working with its old key.*webhook secret entered with it was not applied either/)).toBeInTheDocument();
    expect(screen.getByText("Authenticated as kindevai-x.")).toBeInTheDocument();
    expect(document.body.innerHTML).not.toContain("PRIVATE KEY-----");
    await expectAccessible(container);
  });

  it("says when the new App is in use", async () => {
    const state = serve(app({ candidate: candidate() }));
    await renderApp("/integrations");
    expect(await screen.findByText(/Testing App 43.*works with App 42/)).toBeInTheDocument();
    state.github = app({ appId: 43, updatedAt: "2026-12-12T10:01:00Z" });
    await waitFor(() => expect(screen.getByText("GitHub App 43 is configured.")).toBeInTheDocument(), { timeout: 10_000 });
    await expectStatus("The new GitHub settings are in use.");
  });

  it("asks for the webhook secret of another App", async () => {
    serve(app());
    await renderApp("/integrations");
    const user = userEvent.setup();
    await user.click(within(await card()).getByRole("button", { name: "Set up GitHub" }));
    await user.clear(screen.getByLabelText("App ID"));
    await fill(user, screen.getByLabelText("App ID"), "43");
    expect(screen.getByLabelText("Webhook secret")).toHaveAccessibleDescription(/secret of the new App/);
  });

  it.each([
    ["timeout", "GitHub не ответил за 2 минуты."],
    ["expired", "Приложение 43 ждало вашего решения 24 часа."],
  ])("explains %s in Russian", async (code, text) => {
    serve(app({ candidate: refused(code) }));
    await renderApp("/integrations", "ru");
    expect(await screen.findByText(text)).toBeInTheDocument();
    expect(screen.getByText(/Приложение 42 продолжает работать/)).toBeInTheDocument();
  });

  it("names the repositories that would lose access and uses the App only after the Owner agreed", async () => {
    const state = serve(app({ candidate: waiting() }));
    const bodies: unknown[] = [];
    server.use(
      http.post("/api/integrations/github/candidate/use", async ({ request }) => {
        bodies.push(await request.json());
        if (bodies.length === 1) return apiError(409, "candidate_changed");
        state.github = app({ candidate: waiting({ state: "testing", check: { status: "pending", requestedAt: at, checkedAt: null }, switching: true }) });
        return json(state.github, 202);
      }),
    );
    const { container } = await renderApp("/integrations");
    const user = userEvent.setup();
    const notice = await screen.findByRole("region", { name: "App 43 is not in use yet" });
    expect(notice).toHaveTextContent(/3 repositories would lose access.*App 42 keeps working/);
    expect(notice).toHaveTextContent(/not installed here.*acme\/api, project Alpha.*Permissions missing: Pull requests.*acme\/web, project Alpha.*runners stop registering.*acme\/ci/);
    expect(within(notice).getByRole("link", { name: "Open the App on GitHub" })).toHaveAttribute("href", "https://github.com/apps/kindevai-new/installations/new");
    await expectAccessible(container);

    await user.click(within(notice).getByRole("button", { name: "Use it anyway" }));
    let dialog = screen.getByRole("alertdialog", { name: "Use App 43 now?" });
    expect(dialog).toHaveTextContent(/tests App 43 once more and switches if nothing else would be lost.*key of App 42 is deleted.*acme\/api/);
    expect(bodies).toEqual([]);
    await user.click(within(dialog).getByRole("button", { name: "Use it anyway" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/list changed meanwhile/);
    await user.click(within(notice).getByRole("button", { name: "Use it anyway" }));
    dialog = screen.getByRole("alertdialog", { name: "Use App 43 now?" });
    await user.click(within(dialog).getByRole("button", { name: "Use it anyway" }));
    // Agreed, but tested first: the page says so, and nothing can be pressed twice.
    expect(await within(notice).findByText(/Testing App 43 once more before the switch.*App 42 keeps working/)).toBeInTheDocument();
    expect(within(notice).getByRole("button", { name: "Use it anyway" })).toBeDisabled();
    expect(screen.getByText("GitHub App 42 is configured.")).toBeInTheDocument();
    state.github = app({ appId: 43, updatedAt: "2026-12-12T11:00:00Z" });
    await waitFor(() => expect(screen.getByText("GitHub App 43 is configured.")).toBeInTheDocument(), { timeout: 10_000 });
    expect(screen.queryByText("App 43 is not in use yet")).not.toBeInTheDocument();
    await expectStatus("The new GitHub settings are in use.");
    expect(bodies[1]).toEqual({ appId: 43, losing });
  });

  it("says what changed when more would be lost than the Owner agreed to", async () => {
    const more: LosingRepository[] = [losing[0]!, { fullName: "acme/web", project: "Alpha", reason: "permission_missing", missing: ["contents", "administration"], new: true }];
    serve(app({ candidate: waiting({ changed: true, losing: more }) }));
    const { container } = await renderApp("/integrations");
    const notice = await screen.findByRole("region", { name: "App 43 is not in use yet" });
    expect(within(notice).getByText(/more would be lost than you agreed to.*marked as new/)).toBeInTheDocument();
    expect(within(notice).getByText("Permissions missing: Contents, Administration")).toBeInTheDocument();
    expect(within(notice).getAllByText("New")).toHaveLength(1);
    expect(within(notice).getByText("New").closest("li")).toHaveTextContent("acme/web");
    expect(within(notice).getByRole("button", { name: "Use it anyway" })).toBeEnabled();
    await expectAccessible(container);
  });

  it("folds a long list", async () => {
    serve(app({ candidate: waiting({ losing: Array.from({ length: 10 }, (_, i) => ({ fullName: `acme/s${i + 1}`, reason: "not_installed" })) }) }));
    await renderApp("/integrations");
    const notice = await screen.findByRole("region", { name: "App 43 is not in use yet" });
    expect(within(notice).getByText("and 2 more")).toBeInTheDocument();
    expect(within(notice).getByText("acme/s10")).not.toBeVisible();
  });

  it("tests the waiting App again when the Owner comes back from GitHub, and discards it when asked", async () => {
    const state = serve(app({ candidate: waiting() }));
    let checks = 0;
    server.use(
      http.post("/api/integrations/github/candidate/check", () => {
        checks++;
        state.github = app({ candidate: waiting({ check: { status: "failed", code: "unavailable", requestedAt: at, checkedAt: at }, losing: losing.slice(0, 1) }) });
        return json(app({ candidate: waiting({ state: "testing", check: { status: "pending", requestedAt: at, checkedAt: null } }) }), 202);
      }),
      http.post("/api/integrations/github/candidate/discard", () => {
        state.github = app();
        return json(state.github);
      }),
    );
    await renderApp("/integrations");
    const user = userEvent.setup();
    const notice = await screen.findByRole("region", { name: "App 43 is not in use yet" });
    act(() => void document.dispatchEvent(new Event("visibilitychange")));
    expect(await within(notice).findByRole("button", { name: /Checking/ })).toBeInTheDocument(); // the list stays while it is tested
    expect(notice).toHaveTextContent("acme/web");
    expect(await within(notice).findByText(/The last test failed/, undefined, { timeout: 10_000 })).toBeInTheDocument();
    expect(notice).toHaveTextContent(/1 repository would lose access/);
    act(() => void document.dispatchEvent(new Event("visibilitychange"))); // just tested
    expect(checks).toBe(1);

    await user.click(within(notice).getByRole("button", { name: "Discard the new App" }));
    await user.click(within(screen.getByRole("alertdialog", { name: "Discard App 43?" })).getByRole("button", { name: "Discard the new App" }));
    await waitFor(() => expect(screen.queryByText("App 43 is not in use yet")).not.toBeInTheDocument());
    await expectStatus("The new App is discarded.");
  });
});
