import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, describe, expect, it } from "vitest";
import type { Me } from "../../api/types";
import { apiError, json, server } from "../../test/msw";
import { expectAccessible, fill, renderApp } from "../../test/render";
import { readTgAuthResult } from "./api";

const alice: Me = { id: "u2", login: "alice", role: "user", mustChangePassword: false };
const AUTH_URL =
  "https://oauth.telegram.org/auth?bot_id=123&origin=https%3A%2F%2Fkd.example.com&request_access=write&return_to=https%3A%2F%2Fkd.example.com%2Flogin%2Ftelegram";
const RESULT = "eyJpZCI6NDIsImhhc2giOiJhYmMifQ";

afterEach(() => sessionStorage.clear());

describe("Telegram Login on the website (KIN-148)", () => {
  it("reads tgAuthResult from the fragment", () => {
    expect(readTgAuthResult(`#tgAuthResult=${RESULT}`)).toBe(RESULT);
    expect(readTgAuthResult("#other=1&tgAuthResult=a-b_c==")).toBe("a-b_c==");
    expect(readTgAuthResult("#token=x")).toBe("");
  });

  it("offers the Telegram button only when the server enables it", async () => {
    await renderApp("/login", "en");
    expect(await screen.findByRole("heading", { level: 1, name: "Sign in" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Sign in with Telegram" })).not.toBeInTheDocument();
  });

  it("links the Telegram button to oauth.telegram.org (RU)", async () => {
    server.use(http.get("/api/auth/methods", () => json({ password: true, telegram: { authUrl: AUTH_URL } })));
    const { container } = await renderApp("/login", "ru");
    const button = await screen.findByRole("link", { name: "Войти через Telegram" });
    expect(button).toHaveAttribute("href", AUTH_URL);
    await expectAccessible(container);
    button.addEventListener("click", (e) => e.preventDefault()); // jsdom cannot navigate away
    await userEvent.setup().click(button);
    expect(sessionStorage.getItem("kd_tg_web_intent")).toBe("login");
  });

  it("never posts a result this tab did not ask for (login CSRF)", async () => {
    let posted = false;
    server.use(
      http.post("/api/auth/telegram-web/login", () => {
        posted = true;
        return json({ user: alice });
      }),
    );
    const { container } = await renderApp(`/login/telegram#tgAuthResult=${RESULT}`, "en");
    expect(await screen.findByText(/was not started in this browser tab/)).toBeInTheDocument();
    expect(posted).toBe(false);
    await expectAccessible(container);
  });

  it("posts the raw result once and opens the app", async () => {
    sessionStorage.setItem("kd_tg_web_intent", "login");
    const sent: unknown[] = [];
    let signedIn = false;
    server.use(
      http.get("/api/auth/me", () => (signedIn ? json(alice) : apiError(401, "unauthenticated"))),
      http.post("/api/auth/telegram-web/login", async ({ request }) => {
        sent.push(await request.json());
        signedIn = true;
        return json({ user: alice });
      }),
    );
    await renderApp(`/login/telegram#tgAuthResult=${RESULT}`, "en");
    expect(await screen.findByRole("heading", { level: 1, name: "Overview" })).toBeInTheDocument();
    expect(sent).toEqual([{ tgAuthResult: RESULT }]);
  });

  it("explains an unlinked Telegram account (RU)", async () => {
    sessionStorage.setItem("kd_tg_web_intent", "login");
    server.use(http.post("/api/auth/telegram-web/login", () => apiError(401, "telegram_not_linked")));
    const { container } = await renderApp(`/login/telegram#tgAuthResult=${RESULT}`, "ru");
    expect(await screen.findByRole("heading", { level: 1, name: "Не удалось войти через Telegram" })).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("Этот аккаунт Telegram не привязан ни к одной учётной записи.");
    expect(screen.getByRole("link", { name: "Вернуться ко входу" })).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("says when a result was already used", async () => {
    sessionStorage.setItem("kd_tg_web_intent", "login");
    server.use(http.post("/api/auth/telegram-web/login", () => apiError(401, "telegram_auth_used")));
    await renderApp(`/login/telegram#tgAuthResult=${RESULT}`, "en");
    expect(await screen.findByRole("alert")).toHaveTextContent("This Telegram sign-in was already used.");
  });

  it("explains a visit without a result", async () => {
    await renderApp("/login/telegram", "en");
    expect(await screen.findByText("Telegram did not return a sign-in result. Start again from the sign-in page.")).toBeInTheDocument();
  });

  it("links Telegram from Account after the password is confirmed", async () => {
    sessionStorage.setItem("kd_tg_web_intent", "link");
    let sent: unknown;
    server.use(
      http.get("/api/auth/me", () => json(alice)),
      http.post("/api/telegram/link/web", async ({ request }) => {
        sent = await request.json();
        const body = sent as { password: string };
        if (body.password !== "correct horse battery") return apiError(401, "invalid_credentials", "password");
        return json({ telegramId: "42", username: "ann", linkedAt: "2026-12-07T10:00:00Z" });
      }),
    );
    const user = userEvent.setup();
    const { container } = await renderApp(`/login/telegram#tgAuthResult=${RESULT}`, "en");
    const password = await screen.findByLabelText("Password");
    await fill(user, password, "nope");
    await user.click(screen.getByRole("button", { name: "Link Telegram" }));
    expect(await screen.findByText("Wrong password.")).toBeInTheDocument();
    await user.clear(password);
    await fill(user, password, "correct horse battery");
    await user.click(screen.getByRole("button", { name: "Link Telegram" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Telegram linked" })).toBeInTheDocument();
    expect(sent).toEqual({ tgAuthResult: RESULT, password: "correct horse battery" });
    expect(sessionStorage.getItem("kd_tg_web_intent")).toBeNull();
    await expectAccessible(container);
  });

  it("links a passwordless account after step-up instead of a password (KIN-173, RU)", async () => {
    sessionStorage.setItem("kd_tg_web_intent", "link");
    const sent: unknown[] = [];
    let granted = false;
    server.use(
      http.get("/api/auth/me", () => json({ ...alice, hasPassword: false })),
      http.post("/api/telegram/link/web", async ({ request }) => {
        sent.push(await request.json());
        if (!granted) return json({ error: "step_up_required", message: "confirm", scope: "telegram:link", methods: ["password"] }, 403);
        return json({ telegramId: "42", username: "ann", linkedAt: "2026-12-07T10:00:00Z" });
      }),
      http.post("/api/auth/step-up", async ({ request }) => {
        const body = (await request.json()) as { scope: string };
        expect(body.scope).toBe("telegram:link");
        granted = true;
        return json({ status: "granted", scope: "telegram:link", method: "password", expiresAt: "2026-12-07T10:05:00Z" });
      }),
    );
    const user = userEvent.setup();
    const { container } = await renderApp(`/login/telegram#tgAuthResult=${RESULT}`, "ru");
    await user.click(await screen.findByRole("button", { name: "Подтвердить и привязать" }));
    expect(screen.queryByLabelText("Пароль")).not.toBeInTheDocument();
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog).toHaveTextContent("Привязка или отвязка Telegram для вашей учётной записи");
    await fill(user, within(dialog).getByLabelText("Ваш пароль"), "correct horse battery");
    await user.click(within(dialog).getByRole("button", { name: "Подтвердить паролем" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Telegram привязан" })).toBeInTheDocument();
    expect(sent).toEqual([{ tgAuthResult: RESULT }, { tgAuthResult: RESULT }]);
    await expectAccessible(container);
  });

  it("explains when a passwordless account has no way to confirm yet", async () => {
    sessionStorage.setItem("kd_tg_web_intent", "link");
    server.use(
      http.get("/api/auth/me", () => json({ ...alice, hasPassword: false })),
      http.post("/api/telegram/link/web", () =>
        json({ error: "step_up_required", message: "none", scope: "telegram:link", methods: [] }, 403),
      ),
    );
    const user = userEvent.setup();
    await renderApp(`/login/telegram#tgAuthResult=${RESULT}`, "en");
    await user.click(await screen.findByRole("button", { name: "Confirm and link" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("No way to confirm this is set up for your account yet.");
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  });

  it("offers linking with Telegram sign-in on the account page", async () => {
    server.use(
      http.get("/api/auth/me", () => json(alice)),
      http.get("/api/auth/methods", () => json({ password: true, telegram: { authUrl: AUTH_URL } })),
      http.get("/api/telegram/link", () => json({ configured: true, identity: null, request: null })),
    );
    await renderApp("/account/password", "en");
    const link = await screen.findByRole("link", { name: "Link with Telegram sign-in" });
    expect(link).toHaveAttribute("href", AUTH_URL);
    await waitFor(() => expect(screen.getByRole("button", { name: "Link Telegram" })).toBeInTheDocument());
  });
});
