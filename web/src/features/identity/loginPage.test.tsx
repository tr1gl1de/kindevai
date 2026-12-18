// KIN-151: the branded sign-in page — passkey first, then Telegram, then login and password (collapsed fallback).
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AuthMethods } from "../../api/types";
import { apiError, json, server } from "../../test/msw";
import { expectAccessible, fill, renderApp } from "../../test/render";

const TG_URL = "https://oauth.telegram.org/auth?bot_id=1&origin=https%3A%2F%2Fkd.example.com";

function methods(m: AuthMethods) {
  server.use(http.get("/api/auth/methods", () => json(m)));
}

beforeEach(() => {
  vi.stubGlobal(
    "PublicKeyCredential",
    Object.assign(function PublicKeyCredential() {}, { isConditionalMediationAvailable: () => Promise.resolve(false) }),
  );
  Object.defineProperty(navigator, "credentials", { value: { get: vi.fn<() => Promise<unknown>>(), create: vi.fn<() => Promise<unknown>>() }, configurable: true });
});

afterEach(() => {
  vi.unstubAllGlobals();
  Reflect.deleteProperty(navigator, "credentials");
});

describe("sign-in page (KIN-151)", () => {
  it("offers a passkey first, then Telegram, then login and password behind a disclosure", async () => {
    methods({ password: true, telegram: { authUrl: TG_URL }, passkey: true });
    const { container } = await renderApp("/", "en");
    expect(await screen.findByRole("heading", { level: 1, name: "Sign in" })).toBeInTheDocument();
    const main = screen.getByRole("main");
    expect(within(main).getByText("Collective intelligence. Individual care.")).toBeInTheDocument();
    expect(container.querySelector("svg.kibi")).toHaveAttribute("aria-hidden", "true");

    const passkey = await within(main).findByRole("button", { name: "Sign in with a passkey" });
    const telegram = within(main).getByRole("link", { name: "Sign in with Telegram" });
    const toggle = within(main).getByRole("button", { name: "Use login and password" });
    expect(passkey).toHaveClass("primary");
    expect(telegram).toHaveAttribute("href", TG_URL);
    // Document order is the order of preference.
    expect(passkey.compareDocumentPosition(telegram) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(telegram.compareDocumentPosition(toggle) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByLabelText("Login")).not.toBeInTheDocument();
    await expectAccessible(container);

    await userEvent.setup().click(toggle);
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    const login = screen.getByLabelText("Login");
    expect(login).toHaveFocus();
    expect(login).toHaveAttribute("autocomplete", "username"); // "webauthn" beside it stops Chrome from filling the password (KIN-383)
    // One Honey button per view: the password submit stays secondary while a passkey is offered.
    expect(screen.getByRole("button", { name: "Sign in" })).not.toHaveClass("primary");
    await expectAccessible(container);
  });

  // KIN-456 (spike KIN-444): WebAuthn exists in the Telegram webview, but every passkey ceremony for our RP ID fails there.
  it("offers no passkey sign-in inside the Telegram Mini App, even where the webview has WebAuthn", async () => {
    methods({ password: true, telegram: null, passkey: true });
    server.use(http.post("/api/telegram/login", () => apiError(401, "telegram_not_linked")));
    const launch = { initData: "query_id=1&user=%7B%7D&hash=abc", startParam: "", languageCode: "en" };
    const { container } = await renderApp("/", "en", launch);
    await userEvent.setup().click(await screen.findByRole("button", { name: "Sign in with password" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Sign in" })).toBeInTheDocument();
    expect(await screen.findByLabelText("Login")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Sign in with a passkey" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Sign in" })).toHaveClass("primary");
    await expectAccessible(container);
  });

  it("inside the Telegram Mini App, when only a passkey works, offers to open Kindevai in the browser", async () => {
    methods({ password: false, telegram: null, passkey: true });
    server.use(http.post("/api/telegram/login", () => apiError(401, "telegram_not_linked")));
    const postEvent = vi.fn<(type: string, data: string) => void>();
    vi.stubGlobal("TelegramWebviewProxy", { postEvent });
    const launch = { initData: "query_id=1&user=%7B%7D&hash=abc", startParam: "", languageCode: "ru" };
    const { container } = await renderApp("/", "ru", launch);
    await userEvent.setup().click(await screen.findByRole("button", { name: "Войти по паролю" }));
    expect(await screen.findByText(/Ключ доступа не работает внутри Telegram/)).toBeInTheDocument();
    const open = screen.getByRole("button", { name: "Открыть Kindevai в браузере" });
    expect(open).toHaveClass("primary");
    expect(screen.queryByRole("button", { name: "Войти с ключом доступа" })).not.toBeInTheDocument();
    await expectAccessible(container);
    await userEvent.setup().click(open);
    expect(postEvent).toHaveBeenCalledWith("web_app_open_link", JSON.stringify({ url: `${window.location.origin}/` }));
  });

  it("inside the Telegram Mini App keeps the password first and mentions the browser for a passkey", async () => {
    methods({ password: true, telegram: null, passkey: true });
    server.use(http.post("/api/telegram/login", () => apiError(401, "telegram_not_linked")));
    const launch = { initData: "query_id=1&user=%7B%7D&hash=abc", startParam: "", languageCode: "en" };
    await renderApp("/", "en", launch);
    await userEvent.setup().click(await screen.findByRole("button", { name: "Sign in with password" }));
    expect(await screen.findByLabelText("Login")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Sign in" })).toHaveClass("primary");
    expect(screen.getByText(/A passkey does not work inside Telegram/)).toBeInTheDocument();
    const browser = screen.getByRole("button", { name: "Open Kindevai in a browser" });
    expect(browser).not.toHaveClass("primary");
    expect(screen.getByRole("button", { name: "Sign in" }).compareDocumentPosition(browser) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it("in a browser says nothing about Telegram", async () => {
    methods({ password: true, telegram: null, passkey: true });
    await renderApp("/", "en");
    expect(await screen.findByRole("button", { name: "Sign in with a passkey" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Open Kindevai in a browser" })).not.toBeInTheDocument();
  });

  it("opens the password form at once when it is the only way, and hides unavailable ways", async () => {
    vi.unstubAllGlobals(); // a browser without WebAuthn: the passkey button is hidden even if the server offers it
    methods({ password: true, telegram: null, passkey: true });
    await renderApp("/", "en");
    expect(await screen.findByLabelText("Login")).toHaveAttribute("autocomplete", "username");
    expect(screen.queryByRole("button", { name: "Use login and password" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Sign in with a passkey" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Sign in with Telegram" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Sign in" })).toHaveClass("primary");
  });

  it("names the time to try again after too many attempts", async () => {
    methods({ password: true, telegram: null, passkey: false });
    server.use(
      http.post("/api/auth/login", () =>
        HttpResponse.json({ error: "rate_limited", message: "too many" }, { status: 429, headers: { "Retry-After": "60" } }),
      ),
    );
    await renderApp("/", "en");
    const user = userEvent.setup();
    await fill(user, await screen.findByLabelText("Login"), "alice");
    await fill(user, screen.getByLabelText("Password"), "whatever phrase");
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/Too many sign-in attempts\. Try again after \d{1,2}:\d{2}:\d{2}/);
  });

  it("speaks Russian", async () => {
    methods({ password: true, telegram: { authUrl: TG_URL }, passkey: true });
    const { container } = await renderApp("/", "ru");
    expect(await screen.findByRole("heading", { level: 1, name: "Вход" })).toBeInTheDocument();
    expect(screen.getByText("Коллективный интеллект. Индивидуальная забота.")).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "Войти с ключом доступа" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Войти по логину и паролю" })).toHaveAttribute("aria-expanded", "false");
    await expectAccessible(container);
  });

  // KIN-358: an empty required field says what to enter, not "Fill in this field".
  it("TestRequiredMessageNamesField_Login: names the login and the password", async () => {
    methods({ password: true, telegram: null, passkey: false });
    await renderApp("/", "en");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Sign in" }));
    expect(await screen.findByLabelText("Login")).toHaveAccessibleDescription(/Enter your login/);
    expect(screen.getByLabelText("Password")).toHaveAccessibleDescription(/Enter your password/);
  });
});
