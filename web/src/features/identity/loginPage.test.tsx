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
});
