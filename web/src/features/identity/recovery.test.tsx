import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, fill, renderApp } from "../../test/render";

const TOKEN = "rec_abcdefghijklmnopqrstuvwxyz0123456789ABCDEF";

describe("owner recovery page", () => {
  it("sets a new owner password, revokes passkeys unless kept and signs the owner in", async () => {
    let sent: unknown;
    let previews = 0;
    let signedIn = false;
    server.use(
      http.get("/api/auth/me", () => (signedIn ? json(owner) : apiError(401, "unauthenticated"))),
      http.post("/api/auth/recover/preview", () => {
        previews++;
        return json({
          login: "owner",
          expiresAt: "2026-12-07T12:15:00Z",
          passkeys: [{ id: "pk1", name: "Work laptop", createdAt: "2026-12-01T10:00:00Z" }],
        });
      }),
      http.post("/api/auth/recover", async ({ request }) => {
        sent = await request.json();
        signedIn = true;
        return json({ user: { id: "u1", login: "owner", role: "owner", mustChangePassword: false } });
      }),
    );
    const { container, client } = await renderApp(`/recover#token=${TOKEN}`);
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { level: 1, name: "Recover Owner access" })).toBeInTheDocument();
    expect(await screen.findByText(/Owner account owner/)).toBeInTheDocument();
    expect(screen.getByText("Work laptop")).toBeInTheDocument();
    await expectAccessible(container);

    await fill(user, screen.getByLabelText("New password"), "short");
    await user.click(screen.getByRole("button", { name: "Restore access" }));
    expect(screen.getByLabelText("New password")).toHaveAccessibleDescription(/at least 12/i);
    await user.clear(screen.getByLabelText("New password"));
    await fill(user, screen.getByLabelText("New password"), "a brand new owner secret");
    await fill(user, screen.getByLabelText("Repeat password"), "a brand new owner secret");
    const keepKeys = screen.getByRole("checkbox", { name: /Keep these passkeys/ });
    expect(keepKeys).not.toBeChecked();
    await user.click(keepKeys);
    await user.click(screen.getByRole("button", { name: "Restore access" }));
    expect(await screen.findByRole("heading", { name: "Access restored" })).toHaveFocus();
    expect(sent).toEqual({ token: TOKEN, password: "a brand new owner secret", keepPasskeys: true, keepTelegram: false });
    expect(previews).toBe(1);
    expect(JSON.stringify(client.getMutationCache().getAll().map((m) => m.state.variables))).not.toContain(TOKEN);
    // KIN-199: the next step offered is the review of what changed during the takeover.
    expect(screen.getByRole("button", { name: "Review what changed" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Open the dashboard" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Overview" })).toBeInTheDocument();
  });

  // KIN-196: an attacker may have linked their own Telegram account during a takeover.
  it.each([
    [false, "en", "Keep this Telegram account linked"],
    [true, "ru", "Оставить этот аккаунт Telegram привязанным"],
  ] as const)("shows the linked Telegram account and unlinks it unless kept (keep=%s, %s)", async (keep, lang, label) => {
    let sent: unknown;
    server.use(
      http.post("/api/auth/recover/preview", () =>
        json({
          login: "owner",
          expiresAt: "2026-12-07T12:15:00Z",
          passkeys: [],
          telegram: { id: 4747, username: "mallory", linkedAt: "2026-12-01T10:00:00Z" },
        }),
      ),
      http.post("/api/auth/recover", async ({ request }) => {
        sent = await request.json();
        return json({ user: { id: "u1", login: "owner", role: "owner", mustChangePassword: false } });
      }),
    );
    const { container } = await renderApp(`/recover#token=${TOKEN}`, lang);
    const user = userEvent.setup();
    expect(await screen.findByText(/@mallory/)).toBeInTheDocument();
    expect(screen.getByText(/4747/)).toBeInTheDocument();
    const box = screen.getByRole("checkbox", { name: new RegExp(label) });
    expect(box).not.toBeChecked();
    await expectAccessible(container);
    if (keep) await user.click(box);
    const ru = lang === "ru";
    await fill(user, screen.getByLabelText(ru ? "Новый пароль" : "New password"), "a brand new owner secret");
    await fill(user, screen.getByLabelText(ru ? "Повторите пароль" : "Repeat password"), "a brand new owner secret");
    await user.click(screen.getByRole("button", { name: ru ? "Восстановить доступ" : "Restore access" }));
    await screen.findByRole("heading", { level: 2 });
    expect(sent).toMatchObject({ keepTelegram: keep, keepPasskeys: false });
  });

  it.each([
    ["recovery_used", 410, /already been used/],
    ["recovery_expired", 410, /has expired/],
    ["recovery_revoked", 410, /newer recovery link/],
    ["recovery_invalid", 404, /not valid/],
  ])("explains %s", async (code, status, text) => {
    server.use(http.post("/api/auth/recover/preview", () => apiError(status, code)));
    await renderApp(`/recover#token=${TOKEN}`);
    expect(await screen.findByText(text)).toBeInTheDocument();
    expect(screen.queryByRole("form")).not.toBeInTheDocument();
  });

  it("explains a link without a token, in Russian", async () => {
    const { container } = await renderApp("/recover", "ru");
    expect(await screen.findByRole("heading", { level: 1, name: "Восстановление доступа владельца" })).toBeInTheDocument();
    expect(screen.getByText(/ссылка восстановления недействительна/)).toBeInTheDocument();
    await expectAccessible(container);
  });
});
