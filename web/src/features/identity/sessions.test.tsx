// KIN-176: Account → Security → Active sessions — list, sign out one, sign out all others, step-up from the Mini App.
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { AccountSession, AccountSessionList, Me } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";

const here: AccountSession = {
  id: "s1", via: "passkey", browser: "Firefox", os: "Linux", network: "203.0.113.0/24",
  createdAt: "2026-12-07T08:00:00Z", lastSeenAt: "2026-12-07T09:00:00Z", current: true,
};
const desktop: AccountSession = {
  id: "s2", via: "password", browser: "Chrome", os: "Windows", network: "2001:db8:abcd::/48",
  createdAt: "2026-12-06T08:00:00Z", lastSeenAt: "2026-12-07T08:30:00Z", current: false,
};
const phone: AccountSession = {
  id: "s3", via: "telegram", browser: "Telegram", os: "Android", network: "",
  createdAt: "2026-12-05T08:00:00Z", lastSeenAt: "2026-12-07T07:00:00Z", current: false,
};
const unknown: AccountSession = { ...phone, id: "s4", via: "telegram_web", browser: "", os: "" };

/** A small stateful sessions API. */
function sessionsServer(initial: AccountSession[]) {
  let list = [...initial];
  server.use(
    http.get("/api/auth/me", () => json<Me>({ ...owner, hasPassword: true })),
    http.get("/api/auth/sessions", () => json<AccountSessionList>({ sessions: list })),
    http.delete("/api/auth/sessions/:id", ({ params }) => {
      list = list.filter((s) => s.id !== params.id);
      return new Response(null, { status: 204 });
    }),
    http.post("/api/auth/sessions/revoke-others", () => {
      const n = list.filter((s) => !s.current).length;
      list = list.filter((s) => s.current);
      return json({ revoked: n });
    }),
  );
}

async function sessionsList() {
  return screen.findByRole("list", { name: "Your sessions" });
}

describe("Active sessions (KIN-176)", () => {
  it("lists sessions with browser, sign-in method, times and network, marking this one", async () => {
    sessionsServer([here, desktop, phone, unknown]);
    const { container } = await renderApp("/account/security", "en");
    expect(await screen.findByRole("heading", { level: 2, name: "Active sessions" })).toBeInTheDocument();
    const [first, second, third, fourth] = within(await sessionsList()).getAllByRole("listitem");
    expect(first).toHaveTextContent("Firefox on Linux");
    expect(first).toHaveTextContent("This session");
    expect(first).toHaveTextContent("Passkey");
    expect(first).toHaveTextContent("active now");
    expect(first).toHaveTextContent("network 203.0.113.0/24");
    expect(within(first!).queryByRole("button")).not.toBeInTheDocument(); // the current one ends by logging out
    expect(second).toHaveTextContent("Chrome on Windows");
    expect(second).toHaveTextContent("Password");
    expect(second).toHaveTextContent(/Signed in .*active/);
    expect(third).toHaveTextContent("Telegram on Android");
    expect(third).toHaveTextContent("Telegram Mini App");
    expect(third).not.toHaveTextContent("network");
    expect(fourth).toHaveTextContent("Unknown browser");
    expect(fourth).toHaveTextContent("Telegram Login");
    expect(screen.getByRole("button", { name: "Sign out session Chrome on Windows" })).toBeInTheDocument();
    expect(screen.getByText("Only the network is shown, never the full address or a location.")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("shows the list in Russian", async () => {
    sessionsServer([here, desktop]);
    await renderApp("/account/security", "ru");
    expect(await screen.findByRole("heading", { level: 2, name: "Активные сеансы" })).toBeInTheDocument();
    const [first, second] = within(await screen.findByRole("list", { name: "Ваши сеансы" })).getAllByRole("listitem");
    expect(first).toHaveTextContent("Этот сеанс");
    expect(second).toHaveTextContent("Chrome, Windows");
    expect(screen.getByRole("button", { name: "Завершить все другие сеансы" })).toBeInTheDocument();
  });

  it("says when only this browser is signed in and offers no sign-out", async () => {
    sessionsServer([here]);
    await renderApp("/account/security", "en");
    expect(await screen.findByText("No other sessions. Only this browser is signed in.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Sign out all other sessions" })).not.toBeInTheDocument();
  });

  it("shows loading, then an error with a retry", async () => {
    let fail = true;
    server.use(
      http.get("/api/auth/me", () => json<Me>({ ...owner, hasPassword: true })),
      http.get("/api/auth/sessions", () => (fail ? apiError(500, "internal") : json<AccountSessionList>({ sessions: [here] }))),
    );
    await renderApp("/account/security", "en");
    const region = await screen.findByRole("region", { name: "Active sessions" });
    const retry = await within(region).findByRole("button", { name: "Try again" });
    fail = false;
    await userEvent.setup().click(retry);
    expect(await sessionsList()).toBeInTheDocument();
  });

  it("signs out one session after a confirmation that names it", async () => {
    sessionsServer([here, desktop, phone]);
    const { container } = await renderApp("/account/security", "en");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Sign out session Chrome on Windows" }));
    const confirm = screen.getByRole("alertdialog", { name: "Sign out “Chrome on Windows”?" });
    expect(confirm).toHaveTextContent("That browser will have to sign in again.");
    await expectAccessible(container);
    await user.click(within(confirm).getByRole("button", { name: "Keep session" }));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Sign out session Chrome on Windows" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Sign out" }));
    await expectStatus("“Chrome on Windows” signed out.");
    await waitFor(() => expect(screen.queryByText("Chrome on Windows")).not.toBeInTheDocument());
    expect(screen.getByRole("list", { name: "Your sessions" })).toHaveFocus();
  });

  it("tells when the session had already ended", async () => {
    sessionsServer([here, desktop]);
    server.use(http.delete("/api/auth/sessions/:id", () => apiError(404, "not_found")));
    await renderApp("/account/security", "en");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Sign out session Chrome on Windows" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Sign out" }));
    await expectStatus("That session had already ended.");
  });

  it("shows a failure next to the list", async () => {
    sessionsServer([here, desktop]);
    server.use(http.delete("/api/auth/sessions/:id", () => apiError(500, "internal")));
    await renderApp("/account/security", "en");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Sign out session Chrome on Windows" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Sign out" }));
    expect(await within(screen.getByRole("region", { name: "Active sessions" })).findByRole("alert")).toBeInTheDocument();
  });

  it("signs out all other sessions, keeping this one", async () => {
    sessionsServer([here, desktop, phone]);
    await renderApp("/account/security", "en");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Sign out all other sessions" }));
    const confirm = screen.getByRole("alertdialog", { name: "Sign out all other sessions?" });
    expect(confirm).toHaveTextContent("2 other sessions will have to sign in again. This one stays signed in.");
    expect(confirm).toHaveTextContent("Your MCP tokens are deleted too.");
    await user.click(within(confirm).getByRole("button", { name: "Sign out all other sessions" }));
    await expectStatus("Signed out 2 other sessions.");
    expect(await screen.findByText("No other sessions. Only this browser is signed in.")).toBeInTheDocument();
    expect(within(await sessionsList()).getAllByRole("listitem")).toHaveLength(1);
  });

  it("confirms with a step-up from the Mini App, then signs the others out", async () => {
    sessionsServer([{ ...phone, current: true }, { ...desktop }]);
    let posts = 0;
    server.use(
      http.post("/api/auth/sessions/revoke-others", () => {
        posts++;
        if (posts === 1) return json({ error: "step_up_required", message: "x", scope: "sessions:revoke", methods: ["password"] }, 403);
        return json({ revoked: 1 });
      }),
      http.get("/api/auth/step-up", () => json({ methods: ["password"] })),
      http.post("/api/auth/step-up", () =>
        json({ status: "granted", scope: "sessions:revoke", method: "password", expiresAt: "2026-12-07T10:05:00Z" }),
      ),
    );
    await renderApp("/account/security", "en");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Sign out all other sessions" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Sign out all other sessions" }));

    const stepUp = await screen.findByRole("alertdialog");
    expect(stepUp).toHaveTextContent("Signing out your other sessions");
    await fill(user, await within(stepUp).findByLabelText(/password/i), "correct horse battery");
    await user.click(within(stepUp).getByRole("button", { name: "Confirm with password" }));

    await expectStatus("Signed out 1 other session.");
    expect(posts).toBe(2);
  });
});
