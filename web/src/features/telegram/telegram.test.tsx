import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { Me, TelegramLinkStatus, TelegramSettings } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";
import { applyThemeParams } from "./client";
import { parseLaunch, startTarget, type TelegramLaunch } from "./webapp";
import { startPath } from "./StartRedirect";

const INIT = "query_id=AAQ&user=%7B%22id%22%3A42%2C%22first_name%22%3A%22Ann%22%2C%22language_code%22%3A%22ru%22%7D&auth_date=1800000000&hash=abc";
const launch = (startParam = ""): TelegramLaunch => ({ initData: INIT, startParam, languageCode: "ru" });
const alice: Me = { id: "u2", login: "alice", role: "user", mustChangePassword: false };

describe("Telegram launch data", () => {
  it("reads initData, the start parameter and the language from the URL fragment", () => {
    const signed = INIT + "&start_param=link_abc";
    const l = parseLaunch(`#tgWebAppData=${encodeURIComponent(signed)}&tgWebAppVersion=8.0`);
    expect(l).toEqual({ initData: signed, startParam: "link_abc", languageCode: "ru" });
    expect(parseLaunch("#token=x")).toBeNull();
    expect(startTarget("link_abc")).toEqual({ kind: "link", token: "abc" });
    expect(startTarget("invite_x-y_z")).toEqual({ kind: "invite", token: "x-y_z" });
    expect(startTarget("other_1")).toBeNull();
  });

  it("maps notification deep links to their pages, a finished task to its task page (KIN-62)", () => {
    expect(startPath({ kind: "task", token: "T1" })).toBe("/tasks/T1#chat"); // KIN-145: opens the plan chat
    expect(startPath({ kind: "approval", token: "AP1" })).toBe("/approvals/AP1");
    expect(startPath({ kind: "alert", token: "A1" })).toBe("/alerts");
    expect(startPath({ kind: "link", token: "x" })).toBeNull();
    expect(startTarget("task_T1")).toEqual({ kind: "task", token: "T1" });
    // KIN-134: a file too large for Telegram opens its task with that file's preview.
    expect(startTarget("artifact_T1_A2")).toEqual({ kind: "artifact", token: "T1_A2" });
    expect(startPath({ kind: "artifact", token: "T1_A2" })).toBe("/tasks/T1#file-A2");
    expect(startPath({ kind: "artifact", token: "T1" })).toBeNull();
    // KIN-144: the digest of folded task updates opens the task list.
    expect(startTarget("tasks_all")).toEqual({ kind: "tasks", token: "all" });
    expect(startPath({ kind: "tasks", token: "all" })).toBe("/tasks");
  });

  it("maps the built-in tracker's deep links to the card, the board and the blockers (KIN-249)", () => {
    const open = (param: string) => {
      const target = startTarget(param);
      return target && startPath(target);
    };
    expect(open("issue_PAY-12")).toBe("/issues/PAY-12");
    expect(open("issue_nope")).toBeNull();
    expect(open("board_p1")).toBe("/projects/p1/board");
    expect(open("blockers_all")).toBe("/blockers");
    expect(open("blockers_p1")).toBe("/blockers?projectId=p1");
    expect(open("board_p1/../x")).toBeNull();
  });

  // KIN-575: a task message names the place its news is in; task_ links already sent keep opening the plan chat.
  it("maps work_ to the task page and chat_ to the project chat, keeping task_ (KIN-575)", () => {
    const open = (param: string) => {
      const target = startTarget(param);
      return target && startPath(target);
    };
    expect(open("task_T1")).toBe("/tasks/T1#chat");
    expect(open("work_T1")).toBe("/tasks/T1");
    expect(open("chat_p-1_a")).toBe("/projects/p-1_a/chat");
    expect(open("work_")).toBeNull();
    expect(open("chat_p1/../x")).toBeNull();
  });

  it("applies only colour theme params as --tg-theme-* variables", () => {
    const el = document.createElement("div");
    applyThemeParams(JSON.stringify({ bg_color: "#112233", button_text_color: "#fff", evil: "red;}", "x-y": "#000" }), el);
    expect(el.style.getPropertyValue("--tg-theme-bg-color")).toBe("#112233");
    expect(el.style.getPropertyValue("--tg-theme-button-text-color")).toBe("#fff");
    expect(el.style.getPropertyValue("--tg-theme-evil")).toBe("");
    applyThemeParams("not json", el);
  });

  // KIN-111: tokens Telegram does not set (warn, danger, borders) follow Telegram's light or dark background,
  // not the OS scheme, so they keep their contrast against Telegram's text colour.
  it("switches the theme to match Telegram's background", () => {
    const el = document.createElement("div");
    applyThemeParams(JSON.stringify({ bg_color: "#17212b", text_color: "#f5f5f5" }), el);
    expect(el.dataset.theme).toBe("dark");
    applyThemeParams(JSON.stringify({ bg_color: "#fff" }), el);
    expect(el.dataset.theme).toBe("light");
    // KIN-114: a theme without a background drops the earlier choice instead of keeping it stale.
    applyThemeParams(JSON.stringify({ text_color: "#000" }), el);
    expect(el.dataset.theme).toBeUndefined();
    const plain = document.createElement("div");
    applyThemeParams(JSON.stringify({ text_color: "#000" }), plain);
    expect(plain.dataset.theme).toBeUndefined();
  });
});

describe("Mini App sign-in", () => {
  it("signs in with the raw initData and opens the app", async () => {
    let sent: unknown;
    let signedIn = false;
    server.use(
      http.get("/api/auth/me", () => (signedIn ? json(alice) : apiError(401, "unauthenticated"))),
      http.post("/api/telegram/login", async ({ request }) => {
        sent = await request.json();
        signedIn = true;
        return json({ user: alice });
      }),
    );
    await renderApp("/", "en", launch());
    expect(await screen.findByRole("heading", { level: 1, name: "Overview" })).toBeInTheDocument();
    expect(sent).toEqual({ initData: INIT });
  });

  // KIN-575: a start link only navigates; a foreign or unknown id gets the page's own "not found".
  it.each([
    ["chat_nope", "/api/projects/nope", "Project not found"],
    ["work_nope", "/api/tasks/nope", "Task not found"],
  ])("opens %s as a plain not-found page", async (param, api, heading) => {
    server.use(
      http.get("/api/auth/me", () => json(alice)),
      http.post("/api/telegram/login", () => json({ user: alice })),
      http.get(api, () => apiError(404, "not_found")),
    );
    await renderApp("/", "en", launch(param));
    expect(await screen.findByText(heading)).toBeInTheDocument();
  });

  it("explains an unlinked Telegram account and offers the password (RU)", async () => {
    server.use(http.post("/api/telegram/login", () => apiError(401, "telegram_not_linked")));
    const { container } = await renderApp("/", "ru", launch());
    expect(await screen.findByRole("heading", { level: 1, name: "Этот аккаунт Telegram не привязан" })).toBeInTheDocument();
    await expectAccessible(container);
    await userEvent.setup().click(screen.getByRole("button", { name: "Войти по паролю" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Вход" })).toBeInTheDocument();
  });

  it("asks to reopen the app when initData is too old", async () => {
    server.use(http.post("/api/telegram/login", () => apiError(401, "telegram_auth_expired")));
    await renderApp("/", "en", launch());
    expect(await screen.findByRole("alert")).toHaveTextContent("Close the app and open it again from Telegram.");
  });
});

describe("Link Telegram — Mini App side", () => {
  it("shows the target account, confirms and shows the code for the website", async () => {
    const calls: string[] = [];
    server.use(
      http.post("/api/telegram/link/preview", () => {
        calls.push("preview");
        return json({ login: "alice", expiresAt: "2026-11-24T12:10:00Z" });
      }),
      http.post("/api/telegram/link/confirm", async ({ request }) => {
        calls.push(`confirm ${JSON.stringify(await request.json())}`);
        return json({ login: "alice", expiresAt: "2026-11-24T12:10:00Z", code: "123456" });
      }),
    );
    const { container } = await renderApp("/", "en", launch("link_abc"));
    expect(await screen.findByText("Link this Telegram account to the account alice?")).toBeInTheDocument();
    await expectAccessible(container);
    await userEvent.setup().click(screen.getByRole("button", { name: "Link to alice" }));
    expect(await screen.findByRole("heading", { name: "Enter this code on the website" })).toHaveFocus();
    expect(screen.getByText("123456")).toBeInTheDocument();
    expect(calls).toEqual(["preview", `confirm ${JSON.stringify({ initData: INIT })}`]);
    await expectAccessible(container);
    server.use(http.post("/api/telegram/login", () => json({ user: alice })));
    await userEvent.setup().click(screen.getByRole("button", { name: "I entered the code — continue" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Overview" })).toBeInTheDocument();
  });

  it("explains a link already opened by someone else", async () => {
    server.use(http.post("/api/telegram/link/preview", () => apiError(409, "link_claimed")));
    await renderApp("/", "en", launch("link_abc"));
    expect(await screen.findByRole("alert")).toHaveTextContent("already opened by another Telegram account");
  });
});

describe("Link Telegram — website side", () => {
  it("creates the link, takes the code from Telegram, then unlinks", async () => {
    let status: TelegramLinkStatus = { configured: true, identity: null, request: null };
    let code: unknown;
    server.use(
      http.get("/api/auth/me", () => json(alice)),
      http.get("/api/telegram/link", () => json(status)),
      http.post("/api/telegram/link", () => {
        status = { ...status, request: { state: "awaiting_code", expiresAt: "2026-11-24T12:10:00Z", telegramName: "@ann" } };
        return json({ state: "awaiting_telegram", expiresAt: "2026-11-24T12:10:00Z", url: "https://t.me/kindev_bot/app?startapp=link_tok" }, 201);
      }),
      http.post("/api/telegram/link/complete", async ({ request }) => {
        code = await request.json();
        if ((code as { code: string }).code !== "123456") return apiError(422, "link_code_wrong", "code");
        status = { configured: true, identity: { telegramId: "42", username: "ann", linkedAt: "2026-11-24T12:05:00Z" }, request: null };
        return json(status.identity);
      }),
      http.delete("/api/telegram/link", () => {
        status = { configured: true, identity: null, request: null };
        return new Response(null, { status: 204 });
      }),
    );
    const { container } = await renderApp("/account/password");
    const user = userEvent.setup();
    const section = await screen.findByRole("region", { name: "Telegram" });
    await user.click(await within(section).findByRole("button", { name: "Link Telegram" }));
    // The mocked status already moved on: the code form appears.
    const form = await within(section).findByRole("form", { name: "Confirmation code" });
    expect(within(section).getByText(/Confirmed in Telegram by @ann/)).toBeInTheDocument();
    await expectAccessible(container);
    await user.click(within(form).getByRole("button", { name: "Link this account" }));
    expect(within(form).getByLabelText("Code from Telegram")).toHaveFocus();
    await fill(user, within(form).getByLabelText("Code from Telegram"), "654321");
    await user.click(within(form).getByRole("button", { name: "Link this account" }));
    expect(await within(form).findByText(/Wrong code/)).toBeInTheDocument();
    await user.clear(within(form).getByLabelText("Code from Telegram"));
    await fill(user, within(form).getByLabelText("Code from Telegram"), "123 456");
    await user.click(within(form).getByRole("button", { name: "Link this account" }));
    await expectStatus("Telegram is linked.");
    expect(code).toEqual({ code: "123456" });
    expect(await within(section).findByText(/Linked to Telegram @ann/)).toBeInTheDocument();

    await user.click(within(section).getByRole("button", { name: "Unlink Telegram" }));
    const dialog = screen.getByRole("alertdialog", { name: "Unlink Telegram from this account?" });
    await user.click(within(dialog).getByRole("button", { name: "Unlink Telegram" }));
    await expectStatus("Telegram is unlinked.");
    expect(await within(section).findByRole("button", { name: "Link Telegram" })).toBeInTheDocument();
  });

  it("shows the one-time link while waiting for Telegram", async () => {
    let status: TelegramLinkStatus = { configured: true, identity: null, request: null };
    server.use(
      http.get("/api/auth/me", () => json(alice)),
      http.get("/api/telegram/link", () => json(status)),
      http.post("/api/telegram/link", () => {
        status = { ...status, request: { state: "awaiting_telegram", expiresAt: "2026-11-24T12:10:00Z" } };
        return json({ state: "awaiting_telegram", expiresAt: "2026-11-24T12:10:00Z", url: "https://t.me/kindev_bot/app?startapp=link_tok" }, 201);
      }),
    );
    await renderApp("/account/password");
    const section = await screen.findByRole("region", { name: "Telegram" });
    await userEvent.setup().click(await within(section).findByRole("button", { name: "Link Telegram" }));
    expect(await within(section).findByRole("link", { name: "https://t.me/kindev_bot/app?startapp=link_tok" })).toBeInTheDocument();
    expect(within(section).getByText("Waiting for the confirmation in Telegram…")).toBeInTheDocument();
  });

  it.each([
    ["awaiting_code", "This is not me — cancel"],
    ["awaiting_telegram", "Cancel linking"],
  ] as const)("KIN-635: says when the link could not be cancelled (%s)", async (state, button) => {
    let status: TelegramLinkStatus = { configured: true, identity: null, request: null };
    server.use(
      http.get("/api/auth/me", () => json(alice)),
      http.get("/api/telegram/link", () => json(status)),
      http.post("/api/telegram/link", () => {
        status = { ...status, request: { state, expiresAt: "2026-11-24T12:10:00Z" } };
        return json({ state: "awaiting_telegram", expiresAt: "2026-11-24T12:10:00Z", url: "https://t.me/kindev_bot/app?startapp=link_tok" }, 201);
      }),
      http.post("/api/telegram/link/cancel", () => apiError(500, "internal")),
    );
    await renderApp("/account/password");
    const user = userEvent.setup();
    const section = await screen.findByRole("region", { name: "Telegram" });
    await user.click(await within(section).findByRole("button", { name: "Link Telegram" }));
    await user.click(await within(section).findByRole("button", { name: button }));
    expect(await within(section).findByRole("alert")).toBeInTheDocument();
  });

  it("says when Telegram is not set up", async () => {
    server.use(http.get("/api/auth/me", () => json(alice)));
    await renderApp("/account/password");
    expect(await screen.findByText(/not set up on this platform yet\. Ask the Owner to set it up\./)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Set up Telegram" })).not.toBeInTheDocument();
  });

  // KIN-188: the Owner is the one who sets Telegram up, so the Owner gets the way there instead of "Ask the Owner".
  it("links the Owner to the Telegram settings when Telegram is not set up", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    await renderApp("/account/security");
    const link = await screen.findByRole("link", { name: "Set up Telegram" });
    expect(link).toHaveAttribute("href", "/settings/telegram");
    expect(screen.queryByText(/Ask the Owner/)).not.toBeInTheDocument();
  });

  it("links the Owner to the Telegram settings in Russian", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    await renderApp("/account/security", "ru");
    expect(await screen.findByRole("link", { name: "Настроить Telegram" })).toHaveAttribute("href", "/settings/telegram");
    expect(screen.queryByText(/Попросите владельца/)).not.toBeInTheDocument();
  });
});

describe("Telegram settings (owner)", () => {
  it.each([
    ["folds the BotFather steps once the bot is saved (KIN-585)", 0, false],
    ["leaves the BotFather steps open when the person opened them (KIN-585)", 2, true],
  ])("%s", async (_name, clicks, staysOpen) => {
    let settings: TelegramSettings = { configured: false, botUsername: "", appShortName: "", tokenSet: false, updatedAt: null };
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/telegram/settings", () => json(settings)),
      http.put("/api/telegram/settings", () => {
        settings = { configured: true, botUsername: "kindev_bot", appShortName: "app", tokenSet: true, updatedAt: "2026-11-24T12:00:00Z" };
        return json(settings);
      }),
    );
    await renderApp("/settings/telegram");
    const user = userEvent.setup();
    const form = await screen.findByRole("form", { name: "Telegram" });
    const summary = screen.getByText(/send \/newbot/).closest("details")!.querySelector("summary")!;
    const steps = summary.closest("details")!;
    expect(steps).toHaveAttribute("open");
    // Shutting and opening them again is the person's own choice.
    for (let i = 0; i < clicks; i++) {
      await user.click(summary);
      await waitFor(() => expect(steps.hasAttribute("open")).toBe(i % 2 === 1));
    }
    await fill(user, within(form).getByLabelText("Bot username"), "@kindev_bot");
    await fill(user, within(form).getByLabelText("Mini App short name"), "app");
    await fill(user, within(form).getByLabelText("Bot token"), "123456789:TEST_token-for-unit-tests_only_000");
    await user.click(within(form).getByRole("button", { name: "Save Telegram settings" }));
    await screen.findByText("Set up");
    await waitFor(() => expect(steps.hasAttribute("open")).toBe(staysOpen));
  });

  it("saves the bot and keeps the token write-only", async () => {
    let settings: TelegramSettings = { configured: false, botUsername: "", appShortName: "", tokenSet: false, updatedAt: null };
    let saved: unknown;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/telegram/settings", () => json(settings)),
      http.put("/api/telegram/settings", async ({ request }) => {
        saved = await request.json();
        settings = { configured: true, botUsername: "kindev_bot", appShortName: "app", tokenSet: true, updatedAt: "2026-11-24T12:00:00Z" };
        return json(settings);
      }),
    );
    const { container, client } = await renderApp("/settings");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: "Telegram" }));
    const form = await screen.findByRole("form", { name: "Telegram" });
    expect(screen.getByText("Not set up")).toBeInTheDocument();
    expect(screen.getByText(/send \/newbot/)).toBeInTheDocument(); // KIN-279: where each value comes from
    expect(within(form).getByLabelText("Bot token")).toHaveAccessibleDescription(/\/mybots.*API Token/);
    await expectAccessible(container);
    // KIN-567: the page has this one action, so it is the main one before anything is typed.
    expect(within(form).getByRole("button", { name: "Save Telegram settings" })).toHaveClass("primary");
    await user.click(within(form).getByRole("button", { name: "Save Telegram settings" }));
    expect(within(form).getByLabelText("Bot username")).toHaveFocus();
    expect(within(form).getByText("Paste the bot token from BotFather.")).toBeInTheDocument();
    await fill(user, within(form).getByLabelText("Bot username"), "@kindev_bot");
    await fill(user, within(form).getByLabelText("Mini App short name"), "app");
    const token = "123456789:TEST_token-for-unit-tests_only_000";
    await fill(user, within(form).getByLabelText("Bot token"), token);
    await user.click(within(form).getByRole("button", { name: "Save Telegram settings" }));
    await expectStatus("Telegram settings saved.");
    expect(saved).toEqual({ botUsername: "@kindev_bot", appShortName: "app", botToken: token });
    await waitFor(() => expect(within(form).getByLabelText("Bot token")).toHaveValue(""));
    expect(within(form).getByText(/Leave empty to keep it/)).toBeInTheDocument();
    expect(screen.getByText("Set up")).toBeInTheDocument();
    expect(within(form).queryByText("Unsaved changes")).not.toBeInTheDocument();
    await waitFor(() => expect(JSON.stringify(client.getMutationCache().getAll().map((m) => m.state.variables))).not.toContain(token));
  });
});

describe("Invitation from the Mini App", () => {
  it("accepts with initData and continues to the Telegram sign-in", async () => {
    let accepted: unknown;
    let signedIn = false;
    server.use(
      http.get("/api/auth/me", () => (signedIn ? json(alice) : apiError(401, "unauthenticated"))),
      http.post("/api/invitations/preview", () => json({ projectName: "Alpha", role: "member", expiresAt: "2026-11-27T10:00:00Z" })),
      http.post("/api/invitations/accept", async ({ request }) => {
        accepted = await request.json();
        return json({ user: { ...alice, login: "dave" } }, 201);
      }),
      http.post("/api/telegram/login", () => {
        signedIn = true;
        return json({ user: alice });
      }),
    );
    await renderApp("/", "en", launch("invite_tok123"));
    const user = userEvent.setup();
    const form = await screen.findByRole("form", { name: "Join by invitation" });
    await fill(user, within(form).getByLabelText("Login"), "dave");
    await fill(user, within(form).getByLabelText("Password"), "a long enough password");
    await user.click(within(form).getByRole("button", { name: "Create account" }));
    expect(await screen.findByText(/linked to this Telegram account/)).toBeInTheDocument();
    expect(accepted).toEqual({ token: "tok123", login: "dave", password: "a long enough password", initData: INIT });
    await user.click(screen.getByRole("button", { name: "Continue" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Overview" })).toBeInTheDocument();
  });
});
