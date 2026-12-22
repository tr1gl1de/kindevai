import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { Account, Me } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";

const carol: Account = {
  id: "u2", login: "carol", role: "user", mustChangePassword: false, disabled: false, createdAt: "2026-11-24T10:00:00Z",
};

describe("forced password change", () => {
  it("blocks the app until a new password is set", async () => {
    let me: Me = { id: "u2", login: "carol", role: "user", mustChangePassword: true };
    let body: unknown;
    server.use(
      http.get("/api/auth/me", () => json(me)),
      http.post("/api/auth/password", async ({ request }) => {
        body = await request.json();
        me = { ...me, mustChangePassword: false };
        return new Response(null, { status: 204 });
      }),
    );
    const { container } = await renderApp("/projects");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { level: 1, name: "Set your password" })).toBeInTheDocument();
    expect(screen.queryByRole("navigation", { name: "Main" })).not.toBeInTheDocument();
    await expectAccessible(container);
    await fill(user, screen.getByLabelText("Current (temporary) password"), "temp-pass-12345");
    expect(screen.queryByLabelText(/repeat/i)).not.toBeInTheDocument();
    await fill(user, screen.getByLabelText("New password"), "carol's own phrase");
    await user.click(screen.getByRole("button", { name: "Save password" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Projects" })).toBeInTheDocument();
    expect(body).toEqual({ currentPassword: "temp-pass-12345", newPassword: "carol's own phrase" });
  });

  it("explains a wrong current password", async () => {
    server.use(
      http.get("/api/auth/me", () => json({ ...owner, mustChangePassword: true })),
      http.post("/api/auth/password", () => apiError(401, "invalid_credentials", "currentPassword")),
    );
    await renderApp("/");
    const user = userEvent.setup();
    await fill(user, await screen.findByLabelText("Current (temporary) password"), "nope");
    await fill(user, screen.getByLabelText("New password"), "a brand new phrase");
    await user.click(screen.getByRole("button", { name: "Save password" }));
    expect(await screen.findByLabelText("Current (temporary) password")).toHaveAccessibleDescription(/current password is wrong/i);
  });
});

describe("users page (owner)", () => {
  it("creates a user and shows the temporary password once", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    const accounts: Account[] = [{ ...carol, id: "u1", login: "owner", role: "owner" }];
    server.use(
      http.get("/api/users", () => json(accounts)),
      http.post("/api/users", async ({ request }) => {
        const { login } = (await request.json()) as { login: string };
        if (login === "owner") return apiError(409, "login_taken", "login");
        const u = { ...carol, login, mustChangePassword: true };
        accounts.push(u);
        return json({ user: u, temporaryPassword: "Tmp7pass8word9xy" }, 201);
      }),
    );
    const { container, client } = await renderApp("/users");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { level: 1, name: "Users" })).toBeInTheDocument();
    await expectAccessible(container);
    await user.click(screen.getByRole("button", { name: "New account" }));
    const form = screen.getByRole("dialog", { name: "New account" });
    await fill(user, within(form).getByLabelText("Login"), "owner");
    await user.click(within(form).getByRole("button", { name: "Create account" }));
    expect(await within(form).findByLabelText("Login")).toHaveAccessibleDescription(/already taken/i);
    await user.clear(within(form).getByLabelText("Login"));
    await fill(user, within(form).getByLabelText("Login"), "carol");
    await user.click(within(form).getByRole("button", { name: "Create account" }));
    const secret = await screen.findByRole("region", { name: "Temporary password for carol" });
    expect(within(secret).getByText("Tmp7pass8word9xy")).toBeInTheDocument();
    expect(within(secret).getByText(/shown only once/i)).toBeInTheDocument();
    expect(within(secret).getByRole("heading", { name: "Temporary password for carol" })).toHaveFocus();
    expect(await screen.findByRole("cell", { name: "carol" })).toBeInTheDocument();
    // One secret at a time: new creates/resets wait until this one is acknowledged.
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "New account" })).toBeDisabled(); // first this password, then the next
    await user.click(within(secret).getByRole("button", { name: "Done" }));
    expect(screen.queryByText("Tmp7pass8word9xy")).not.toBeInTheDocument();
    expect(JSON.stringify(client.getMutationCache().getAll().map((m) => m.state.data))).not.toContain("Tmp7pass8word9xy");
  });

  it("disables with confirmation and resets passwords", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    let current = { ...carol };
    server.use(
      http.get("/api/users", () => json([current])),
      http.post("/api/users/u2/disable", () => {
        current = { ...current, disabled: true };
        return new Response(null, { status: 204 });
      }),
      http.post("/api/users/u2/reset-password", () => json({ temporaryPassword: "Reset2pass3word4" })),
    );
    await renderApp("/users");
    const user = userEvent.setup();
    // KIN-156: secondary and destructive row actions sit in the row's overflow menu.
    await user.click(await screen.findByRole("button", { name: "Actions for carol" }));
    await user.click(screen.getByRole("menuitem", { name: "Disable" }));
    const dialog = screen.getByRole("alertdialog", { name: "Disable carol?" });
    await user.click(within(dialog).getByRole("button", { name: "Disable" }));
    await expectStatus("carol is disabled and signed out everywhere.");
    expect(await screen.findByText("Disabled")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Enable carol" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Actions for carol" }));
    expect(screen.queryByRole("menuitem", { name: "Disable" })).not.toBeInTheDocument();
    await user.click(screen.getByRole("menuitem", { name: "Reset password" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Reset password" }));
    expect(await screen.findByText("Reset2pass3word4")).toBeInTheDocument();
  });

  it("takes the temporary password off the screen once the list is refused (KIN-600)", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/users", () => json([carol])),
      http.post("/api/users/u2/reset-password", () => json({ temporaryPassword: "Reset2pass3word4" })),
    );
    const { client } = await renderApp("/users");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Actions for carol" }));
    await user.click(screen.getByRole("menuitem", { name: "Reset password" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Reset password" }));
    await screen.findByText("Reset2pass3word4");
    server.use(http.get("/api/users", () => apiError(403, "forbidden")));
    await client.invalidateQueries();
    await waitFor(() => expect(screen.queryByText("Reset2pass3word4")).not.toBeInTheDocument());
  });

  it("is not available to other users", async () => {
    server.use(http.get("/api/auth/me", () => json({ id: "u2", login: "bob", role: "user", mustChangePassword: false })));
    await renderApp("/users");
    expect(await screen.findByRole("heading", { level: 1, name: "Only for the Owner" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Users" })).not.toBeInTheDocument();
  });
});

describe("change password from the menu", () => {
  it("is reachable from the shell and confirms success", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.post("/api/auth/password", () => new Response(null, { status: 204 })),
    );
    await renderApp("/");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "User menu: owner" }));
    await user.click(screen.getByRole("link", { name: "Security" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Security" })).toBeInTheDocument();
    await fill(user, screen.getByLabelText("Current password"), "correct horse battery");
    await fill(user, screen.getByLabelText("New password"), "an even better phrase");
    await user.click(screen.getByRole("button", { name: "Save password" }));
    await expectStatus("Password changed. Other sessions were signed out.");
  });
});

it("tells the owner when copying is not possible", async () => {
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/users", () => json([])),
    http.post("/api/users", () => json({ user: { ...carol, mustChangePassword: true }, temporaryPassword: "Tmp7pass8word9xy" }, 201)),
  );
  await renderApp("/users");
  const user = userEvent.setup();
  // user-event installs its own clipboard stub in setup(); remove it afterwards to simulate an insecure context.
  Object.defineProperty(navigator, "clipboard", { value: undefined, configurable: true });
  await user.click(await screen.findByRole("button", { name: "New account" }));
  await fill(user, screen.getByLabelText("Login"), "carol");
  await user.click(screen.getByRole("button", { name: "Create account" }));
  await user.click(await screen.findByRole("button", { name: "Copy" }));
  await expectStatus(/select the password and copy it manually/i);
});

describe("first password of a passwordless account (KIN-170)", () => {
  it("sets a password after a step-up, without a current password", async () => {
    let me: Me = { ...owner, hasPassword: false };
    const bodies: unknown[] = [];
    let granted = false;
    server.use(
      http.get("/api/auth/me", () => json(me)),
      http.post("/api/auth/password", async ({ request }) => {
        bodies.push(await request.json());
        if (!granted) return json({ error: "step_up_required", message: "confirm", scope: "account:password", methods: ["telegram"] }, 403);
        me = { ...me, hasPassword: true };
        return new Response(null, { status: 204 });
      }),
      http.post("/api/auth/step-up", () =>
        json({ status: "pending", id: "c1", scope: "account:password", method: "telegram", expiresAt: new Date(Date.now() + 120_000).toISOString() }, 202),
      ),
      http.get("/api/auth/step-up/c1", () => {
        granted = true;
        return json({ status: "granted", id: "c1", scope: "account:password", method: "telegram", expiresAt: "2026-12-07T10:05:00Z" });
      }),
    );
    const { container } = await renderApp("/account/password");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { level: 2, name: "Set a password" })).toBeInTheDocument();
    expect(screen.queryByLabelText("Current password")).not.toBeInTheDocument();
    await expectAccessible(container);
    await fill(user, screen.getByLabelText("New password"), "my first real phrase");
    await user.click(screen.getByRole("button", { name: "Save password" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Confirm it’s you" });
    expect(dialog).toHaveAccessibleDescription(/Setting a password for your account/);
    await user.click(within(dialog).getByRole("button", { name: "Send confirmation to Telegram" }));
    await expectStatus("Password set. Other sessions were signed out.");
    expect(bodies).toEqual([
      { currentPassword: "", newPassword: "my first real phrase" },
      { currentPassword: "", newPassword: "my first real phrase" },
    ]);
    expect(await screen.findByLabelText("Current password")).toBeInTheDocument();
  });

  it("explains when no step-up method is set up", async () => {
    server.use(
      http.get("/api/auth/me", () => json({ ...owner, hasPassword: false })),
      http.post("/api/auth/password", () => json({ error: "step_up_required", message: "none", scope: "account:password", methods: [] }, 403)),
    );
    await renderApp("/account/password", "ru");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { level: 2, name: "Задать пароль" })).toBeInTheDocument();
    await fill(user, screen.getByLabelText("Новый пароль"), "мой первый пароль");
    await user.click(screen.getByRole("button", { name: "Сохранить пароль" }));
    // KIN-442: no way to confirm, so no prompt: the form says what to do.
    expect(await screen.findByRole("alert")).toHaveTextContent(/Привяжите Telegram/);
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  });

  it("switches to the current-password form when a password was set meanwhile", async () => {
    let me: Me = { ...owner, hasPassword: false };
    server.use(
      http.get("/api/auth/me", () => json(me)),
      http.post("/api/auth/password", () => {
        me = { ...me, hasPassword: true };
        return apiError(409, "password_already_set");
      }),
    );
    await renderApp("/account/password");
    const user = userEvent.setup();
    await fill(user, await screen.findByLabelText("New password"), "my first real phrase");
    await user.click(screen.getByRole("button", { name: "Save password" }));
    expect(await screen.findByText(/already has a password/)).toBeInTheDocument();
    expect(await screen.findByLabelText("Current password")).toBeInTheDocument();
  });
});
