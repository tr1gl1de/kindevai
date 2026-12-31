import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { TelegramConnection, TelegramConnectionCheck, TelegramConnectionCheckResult } from "../../api/types";
import { resources } from "../../i18n/resources";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";
import { proxyAddressError, proxyErrorCode } from "./proxyAddress";

const direct: TelegramConnection = { updateMode: "on_demand", proxyUrl: "", proxyCredentialsSet: false, updatedAt: null };
const behindProxy: TelegramConnection = { updateMode: "always", proxyUrl: "socks5://proxy.example.com:1080", proxyCredentialsSet: true, updatedAt: "2026-12-20T10:00:00Z" };
const finished = (over: Partial<TelegramConnectionCheck>): TelegramConnectionCheckResult => ({
  check: { id: "c1", state: "failed", requestedAt: "2026-12-21T10:00:00Z", finishedAt: "2026-12-21T10:00:02Z", ...over },
});

/** The reasons of internal/identity/domain/telegram_connection.go CheckReasons. */
const reasons = ["proxy_unreachable", "proxy_auth_failed", "timeout", "conflict", "bot_token_rejected", "not_configured", "network", "expired", "unknown"] as const;
/** Every validation code the connection API answers for a proxy field. */
const proxyCodes = ["proxy_url_required", "proxy_url_format", "proxy_scheme", "proxy_url_credentials", "proxy_url_path", "proxy_url_query", "proxy_host", "proxy_port",
  "proxy_username_required", "proxy_username_format", "proxy_password_format"] as const;

function serve(connection: TelegramConnection, check: TelegramConnectionCheckResult = { check: null }) {
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/telegram/connection", () => json(connection)),
    http.get("/api/telegram/connection-check", () => json(check)),
  );
}

const open = async (locale: "en" | "ru" = "en") => {
  const app = await renderApp("/settings/telegram", locale);
  const form = await screen.findByRole("form", { name: locale === "en" ? "Connection to Telegram" : "Соединение с Telegram" });
  return { ...app, form, user: userEvent.setup() };
};

describe("Telegram connection settings (owner)", () => {
  it("shows the saved update mode and proxy, and of the login and password only that they are stored", async () => {
    serve(behindProxy);
    const { form, container } = await open();
    expect(within(form).getByRole("radio", { name: "All the time" })).toBeChecked();
    expect(within(form).getByRole("radio", { name: "Only while an answer is awaited" })).not.toBeChecked();
    expect(within(form).getByLabelText("Proxy address")).toHaveValue("socks5://proxy.example.com:1080");
    expect(within(form).getByLabelText("Proxy login")).toHaveValue("");
    expect(within(form).getByLabelText("Proxy password")).toHaveValue("");
    expect(within(form).getByLabelText("Proxy login")).toHaveAccessibleDescription(/A login and a password are stored \(encrypted\)/);
    expect(within(form).getByRole("button", { name: "Save connection settings" })).not.toHaveClass("primary");
    await expectAccessible(container);
  });

  it("without a saved setting: on demand, no proxy, nothing stored", async () => {
    serve(direct);
    const { form } = await open();
    expect(within(form).getByRole("radio", { name: "Only while an answer is awaited" })).toBeChecked();
    expect(within(form).getByLabelText("Proxy address")).toHaveValue("");
    expect(within(form).getByLabelText("Proxy login")).toHaveAccessibleDescription("Only if the proxy asks for one.");
    expect(within(form).queryByRole("checkbox", { name: "Remove the stored login and password" })).not.toBeInTheDocument();
  });

  it("saves the mode and the proxy; the password is gone from the page and the cache after the save", async () => {
    let stored = direct;
    let sent: unknown;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/telegram/connection", () => json(stored)),
      http.put("/api/telegram/connection", async ({ request }) => {
        sent = await request.json();
        stored = { updateMode: "always", proxyUrl: "socks5://proxy.example.com:1080", proxyCredentialsSet: true, updatedAt: "2026-12-22T10:00:00Z" };
        return json(stored);
      }),
    );
    const { form, user, client, container } = await open();
    const password = "TEST-proxy-password-for-unit-tests";
    await user.click(within(form).getByRole("radio", { name: "All the time" }));
    await fill(user, within(form).getByLabelText("Proxy address"), " socks5://proxy.example.com:1080 ");
    await fill(user, within(form).getByLabelText("Proxy login"), "kindevai");
    await fill(user, within(form).getByLabelText("Proxy password"), password);
    expect(within(form).getByText("Unsaved changes")).toBeInTheDocument();
    await user.click(within(form).getByRole("button", { name: "Save connection settings" }));
    await expectStatus("Connection settings saved.");
    expect(sent).toEqual({ updateMode: "always", proxyUrl: "socks5://proxy.example.com:1080", proxyUsername: "kindevai", proxyPassword: password, clearProxyCredentials: false });
    await waitFor(() => expect(within(form).getByLabelText("Proxy password")).toHaveValue(""));
    expect(within(form).getByLabelText("Proxy login")).toHaveValue("");
    expect(within(form).getByLabelText("Proxy login")).toHaveAccessibleDescription(/A login and a password are stored/);
    expect(within(form).queryByText("Unsaved changes")).not.toBeInTheDocument();
    expect(container.innerHTML).not.toContain(password);
    await waitFor(() => expect(JSON.stringify(client.getMutationCache().getAll().map((m) => m.state.variables))).not.toContain(password));
    expect(JSON.stringify(client.getQueryCache().getAll().map((q) => q.state.data))).not.toContain(password);
  });

  it("keeps the stored login and password when both fields stay empty, and removes them on request", async () => {
    const sent: unknown[] = [];
    serve(behindProxy);
    server.use(http.put("/api/telegram/connection", async ({ request }) => {
      sent.push(await request.json());
      return json({ ...behindProxy, updateMode: "on_demand", proxyCredentialsSet: sent.length < 2 });
    }));
    const { form, user } = await open();
    await user.click(within(form).getByRole("radio", { name: "Only while an answer is awaited" }));
    await user.click(within(form).getByRole("button", { name: "Save connection settings" }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toEqual({ updateMode: "on_demand", proxyUrl: "socks5://proxy.example.com:1080", proxyUsername: "", proxyPassword: "", clearProxyCredentials: false });
    await user.click(await within(form).findByRole("checkbox", { name: "Remove the stored login and password" }));
    await user.click(within(form).getByRole("button", { name: "Save connection settings" }));
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]).toMatchObject({ proxyUsername: "", proxyPassword: "", clearProxyCredentials: true });
    await waitFor(() => expect(within(form).queryByRole("checkbox", { name: "Remove the stored login and password" })).not.toBeInTheDocument());
  });

  it("an emptied address removes the proxy: there is nothing to keep or remove beside it", async () => {
    let sent: unknown;
    serve(behindProxy);
    server.use(http.put("/api/telegram/connection", async ({ request }) => {
      sent = await request.json();
      return json({ ...direct, updateMode: "always", updatedAt: "2026-12-22T10:00:00Z" });
    }));
    const { form, user } = await open();
    await user.clear(within(form).getByLabelText("Proxy address"));
    expect(within(form).queryByRole("checkbox", { name: "Remove the stored login and password" })).not.toBeInTheDocument();
    await user.click(within(form).getByRole("button", { name: "Save connection settings" }));
    await waitFor(() => expect(sent).toEqual({ updateMode: "always", proxyUrl: "", proxyUsername: "", proxyPassword: "", clearProxyCredentials: false }));
  });

  it("refuses a wrong address before sending, and shows the server's refusal at its field", async () => {
    let calls = 0;
    serve(direct);
    server.use(http.put("/api/telegram/connection", () => {
      calls++;
      return json({ error: "validation", message: "proxy_host", field: "proxyUrl" }, 422);
    }));
    const { form, user } = await open();
    const address = within(form).getByLabelText("Proxy address");
    await fill(user, address, "ftp://proxy.example.com:21");
    await user.click(within(form).getByRole("button", { name: "Save connection settings" }));
    expect(await within(form).findByText("The address must start with http://, https:// or socks5://.")).toBeInTheDocument();
    expect(address).toHaveFocus();
    expect(address).toBeInvalid();
    expect(calls).toBe(0);
    await user.clear(address);
    await fill(user, address, "http://proxy_.example.com:3128");
    await user.click(within(form).getByRole("button", { name: "Save connection settings" }));
    expect(await within(form).findByText("Enter the host of the proxy: a domain name or an IP address.")).toBeInTheDocument();
    expect(calls).toBe(1);
  });

  it("asks for the address and the login a typed password belongs to", async () => {
    serve(direct);
    const { form, user } = await open();
    await fill(user, within(form).getByLabelText("Proxy password"), "TEST-only");
    await user.click(within(form).getByRole("button", { name: "Save connection settings" }));
    expect(await within(form).findByText("Enter the proxy address the login and password are for.")).toBeInTheDocument();
    expect(within(form).getByText("Enter the login that goes with this password.")).toBeInTheDocument();
    expect(within(form).getByLabelText("Proxy address")).toHaveFocus();
  });

  it("a failed read of the connection leaves the bot's form usable and offers to try again", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/telegram/connection", () => apiError(500, "internal")));
    await renderApp("/settings/telegram");
    expect(await screen.findByRole("form", { name: "Telegram" })).toBeInTheDocument();
    const section = (await screen.findByRole("heading", { name: "Connection to Telegram" })).closest("section")!;
    expect(await within(section).findByRole("button", { name: "Try again" })).toBeInTheDocument();
  });
});

describe("Check connection", () => {
  it("queues a check, waits for it in the background and names the bot that answered", async () => {
    let state: TelegramConnectionCheckResult = { check: null };
    let posts = 0;
    let reads = 0;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/telegram/connection", () => json(behindProxy)),
      http.get("/api/telegram/connection-check", () => {
        if (state.check && ++reads >= 1) state = finished({ state: "ok", botUsername: "kindev_bot", requestedAt: "2026-12-23T10:00:00Z", finishedAt: "2026-12-23T10:00:01Z" });
        return json(state);
      }),
      http.post("/api/telegram/connection-check", () => {
        posts++;
        state = { check: { id: "c2", state: "pending", requestedAt: "2026-12-23T10:00:00Z", finishedAt: null } };
        return json(state, 202);
      }),
    );
    const { user } = await open();
    expect(await screen.findByText(/Not checked yet\./)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Check connection" }));
    expect(await screen.findByText("The check runs in the background; the result appears here.")).toBeInTheDocument();
    expect(await screen.findByText(/Telegram answered as @kindev_bot\./, undefined, { timeout: 4000 })).toBeInTheDocument();
    expect(screen.getByText("Working.")).toBeInTheDocument();
    expect(posts).toBe(1);
    expect(screen.getByRole("button", { name: "Check connection" })).toBeEnabled();
  });

  it.each(reasons.flatMap((r) => [[r, "en"], [r, "ru"]] as const))("explains the reason %s in %s", async (reason, locale) => {
    serve(behindProxy, finished({ reason }));
    await open(locale);
    const text = resources[locale].translation.telegram[`checkReason_${reason}`];
    expect(text.length).toBeGreaterThan(20);
    const line = await screen.findByText(new RegExp(text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")));
    expect(line).toHaveTextContent(locale === "en" ? "Failed." : "Ошибка.");
    expect(line.textContent).not.toMatch(/[a-z]_[a-z]/); // never a raw code
  });

  it("says in plain words who blocks the bot (409) and what a refused proxy login means, in both languages", async () => {
    serve(behindProxy, finished({ reason: "conflict" }));
    const first = await open("ru");
    expect(await screen.findByText(/Обновления этого бота читает другая программа/)).toBeInTheDocument();
    first.unmount();
    serve(behindProxy, finished({ reason: "proxy_auth_failed" }));
    await open("en");
    expect(await screen.findByText(/The proxy refused the login or password\./)).toBeInTheDocument();
  });

  it("shows a reason this build does not know as an unknown failure", async () => {
    serve(behindProxy, finished({ reason: "tls_handshake" }));
    await open();
    const line = await screen.findByText(/a reason Kindevai does not recognise/);
    expect(line).not.toHaveTextContent("tls_handshake");
  });

  it("marks a result older than the saved settings, and checks nothing while changes are unsaved", async () => {
    serve({ ...behindProxy, updatedAt: "2026-12-25T10:00:00Z" }, finished({ state: "ok", botUsername: "kindev_bot" }));
    const { form, user } = await open();
    expect(await screen.findByText(/The settings were changed after this check/)).toBeInTheDocument();
    await user.click(within(form).getByRole("radio", { name: "Only while an answer is awaited" }));
    expect(screen.getByRole("button", { name: "Check connection" })).toBeDisabled();
    expect(screen.getByText("Save the changes first: the check uses the saved settings.")).toBeInTheDocument();
  });

  it.each([
    ["en", 503, "connection_check_unavailable", "The connection check is not available on this server right now. Try again later."],
    ["ru", 429, "rate_limited", resources.ru.translation.errors.rate_limited],
  ] as const)("a refused request is explained (%s, %i)", async (locale, status, code, text) => {
    serve(direct);
    server.use(http.post("/api/telegram/connection-check", () => apiError(status, code)));
    const { user } = await open(locale);
    await user.click(screen.getByRole("button", { name: locale === "en" ? "Check connection" : "Проверить соединение" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(text);
  });
});

describe("Telegram connection texts", () => {
  it("EN and RU have the same telegram keys, with a text for every check reason and proxy validation code", () => {
    const en = resources.en.translation.telegram as Record<string, string>;
    const ru = resources.ru.translation.telegram as Record<string, string>;
    expect(Object.keys(ru).sort()).toEqual(Object.keys(en).sort());
    for (const key of [...reasons.map((r) => `checkReason_${r}`), ...proxyCodes.map((c) => `proxyErr_${c}`)]) {
      expect({ key, text: en[key] }).toEqual({ key, text: expect.stringMatching(/\S/) });
      expect({ key, text: ru[key] }).toEqual({ key, text: expect.stringMatching(/[А-Яа-я]/) });
    }
    for (const code of proxyCodes) expect(proxyErrorCode(code)).toBe(code);
    expect(proxyErrorCode("bot_token_format")).toBeUndefined();
  });
});

describe("proxy address", () => {
  it.each([
    ["http://proxy.example.com:3128", undefined],
    ["https://proxy.example.com:443/", undefined],
    ["SOCKS5://10.0.0.5:1080", undefined],
    ["socks5://[2001:db8::1]:1080", undefined],
    ["", undefined],
    ["proxy.example.com:1080", "proxy_url_format"],
    ["socks5://proxy example.com:1080", "proxy_url_format"],
    ["socks4://proxy.example.com:1080", "proxy_scheme"],
    ["http://user:secret@proxy.example.com:3128", "proxy_url_credentials"],
    ["http://proxy.example.com:3128/path", "proxy_url_path"],
    ["http://proxy.example.com:3128?x=1", "proxy_url_query"],
    ["http://proxy.example.com:3128/#top", "proxy_url_query"],
    ["http://:3128", "proxy_host"],
    ["http://proxy.example.com", "proxy_port"],
    ["http://proxy.example.com:0", "proxy_port"],
    ["http://proxy.example.com:65536", "proxy_port"],
    ["http://proxy.example.com:80a", "proxy_port"],
  ] as const)("%s → %s", (address, code) => {
    expect(proxyAddressError(address, false)).toBe(code);
  });

  it("needs an address once a login or password is typed", () => {
    expect(proxyAddressError("", true)).toBe("proxy_url_required");
    expect(proxyAddressError("http://proxy.example.com:3128", true)).toBeUndefined();
  });
});
