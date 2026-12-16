import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from "vitest";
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

// KIN-443: a passkey-only Owner enrols a new passkey on the recovery page instead of setting a password.
describe("owner recovery with a passkey", () => {
  const CHALLENGE = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8";
  const bytes = (...b: number[]) => new Uint8Array(b).buffer;
  let create: Mock<(opts: CredentialCreationOptions) => Promise<unknown>>;

  beforeEach(() => {
    create = vi.fn<(opts: CredentialCreationOptions) => Promise<unknown>>();
    vi.stubGlobal("PublicKeyCredential", function PublicKeyCredential() {});
    Object.defineProperty(navigator, "credentials", { value: { get: vi.fn<() => Promise<unknown>>(), create }, configurable: true });
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    Reflect.deleteProperty(navigator, "credentials");
  });

  function passkeyOnlyServer(hasPassword = false) {
    const sent: { begin?: unknown; finish?: unknown } = {};
    server.use(
      http.post("/api/auth/recover/preview", () =>
        json({
          login: "owner",
          expiresAt: "2026-12-07T12:15:00Z",
          passkeys: [{ id: "pk1", name: "Lost phone", createdAt: "2026-12-01T10:00:00Z" }],
          hasPassword,
          passkeyEnrolment: true,
        }),
      ),
      http.post("/api/auth/recover/passkey/begin", async ({ request }) => {
        sent.begin = await request.json();
        return json({
          challengeId: "ch-1",
          options: {
            publicKey: {
              rp: { id: "kd.example.com", name: "Kindevai" },
              user: { id: "AQID", name: "owner", displayName: "owner" },
              challenge: CHALLENGE,
              pubKeyCredParams: [{ type: "public-key", alg: -7 }],
              authenticatorSelection: { residentKey: "required", userVerification: "required" },
            },
          },
        });
      }),
      http.post("/api/auth/recover/passkey/finish", async ({ request }) => {
        sent.finish = await request.json();
        return json({ user: { id: "u1", login: "owner", role: "owner", mustChangePassword: false } });
      }),
    );
    return sent;
  }

  const attestation = () => ({
    id: "CQo", rawId: bytes(9, 10), type: "public-key", authenticatorAttachment: "platform",
    getClientExtensionResults: () => ({}),
    response: { clientDataJSON: bytes(1), attestationObject: bytes(2), getTransports: () => ["internal"] },
  });

  it("offers a new passkey first, creates it and restores access without a password", async () => {
    const sent = passkeyOnlyServer();
    create.mockResolvedValue(attestation());
    const { container } = await renderApp(`/recover#token=${TOKEN}`);
    const user = userEvent.setup();
    expect(await screen.findByText(/Add a new passkey or choose a password/)).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: /Add a new passkey/ })).toBeChecked();
    expect(screen.queryByLabelText("New password")).not.toBeInTheDocument();
    await expectAccessible(container);
    await fill(user, screen.getByLabelText("Passkey name"), "Work laptop");
    await user.click(screen.getByRole("button", { name: "Add passkey and restore access" }));
    expect(await screen.findByRole("heading", { name: "Access restored" })).toHaveFocus();
    expect(screen.getByText(/The new passkey is added/)).toBeInTheDocument();
    // The old passkeys were revoked: this one is the only way in now (KIN-443 review).
    expect(screen.getByText(/This passkey is now your only way to sign in/)).toBeInTheDocument();
    expect(screen.queryByText(/Your current password will be removed/)).not.toBeInTheDocument();
    expect(create).toHaveBeenCalledTimes(1);
    expect(sent.begin).toEqual({ token: TOKEN, keepPasskeys: false });
    expect(sent.finish).toMatchObject({ token: TOKEN, challengeId: "ch-1", name: "Work laptop", keepPasskeys: false, keepTelegram: false });
  });

  it("says so quietly when the browser dialog is closed, and can set a password instead", async () => {
    passkeyOnlyServer();
    let password: unknown;
    server.use(
      http.post("/api/auth/recover", async ({ request }) => {
        password = await request.json();
        return json({ user: { id: "u1", login: "owner", role: "owner", mustChangePassword: false } });
      }),
    );
    create.mockRejectedValue(new DOMException("closed", "NotAllowedError"));
    await renderApp(`/recover#token=${TOKEN}`, "ru");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Добавить ключ и восстановить доступ" }));
    expect(await screen.findByText("Ключ не создан. Попробуйте ещё раз или задайте пароль.")).toBeInTheDocument();
    await user.click(screen.getByRole("radio", { name: "Задать пароль" }));
    await fill(user, screen.getByLabelText("Новый пароль"), "a brand new owner secret");
    await fill(user, screen.getByLabelText("Повторите пароль"), "a brand new owner secret");
    await user.click(screen.getByRole("button", { name: "Восстановить доступ" }));
    await screen.findByRole("heading", { level: 2 });
    expect(password).toMatchObject({ token: TOKEN, password: "a brand new owner secret" });
  });

  it("tells an Owner with a password that it will be removed, in English and Russian", async () => {
    passkeyOnlyServer(true);
    create.mockResolvedValue(attestation());
    const { container } = await renderApp(`/recover#token=${TOKEN}`, "ru");
    const user = userEvent.setup();
    expect(await screen.findByText(/Текущий пароль будет удалён/)).toBeInTheDocument();
    await expectAccessible(container);
    // Choosing a password instead hides the notice.
    await user.click(screen.getByRole("radio", { name: "Задать пароль" }));
    expect(screen.queryByText(/Текущий пароль будет удалён/)).not.toBeInTheDocument();
  });

  it("does not warn about a single passkey when the old ones were kept", async () => {
    passkeyOnlyServer(true);
    create.mockResolvedValue(attestation());
    await renderApp(`/recover#token=${TOKEN}`);
    const user = userEvent.setup();
    expect(await screen.findByText(/Your current password will be removed/)).toBeInTheDocument();
    await user.click(screen.getByRole("checkbox", { name: /Keep these passkeys/ }));
    await user.click(screen.getByRole("button", { name: "Add passkey and restore access" }));
    expect(await screen.findByRole("heading", { name: "Access restored" })).toBeInTheDocument();
    expect(screen.queryByText(/This passkey is now your only way to sign in/)).not.toBeInTheDocument();
  });

  it("offers only a password inside the Telegram Mini App, where passkeys do not work (KIN-456)", async () => {
    passkeyOnlyServer();
    await renderApp(`/recover#token=${TOKEN}`, "en", { initData: "query_id=1&user=%7B%7D&hash=abc", startParam: "", languageCode: "en" });
    expect(await screen.findByLabelText("New password")).toBeInTheDocument();
    expect(screen.queryByRole("radio")).not.toBeInTheDocument();
    expect(create).not.toHaveBeenCalled();
  });

  it("offers only a password where this browser cannot create passkeys", async () => {
    vi.unstubAllGlobals();
    passkeyOnlyServer();
    await renderApp(`/recover#token=${TOKEN}`);
    expect(await screen.findByLabelText("New password")).toBeInTheDocument();
    expect(screen.queryByRole("radio")).not.toBeInTheDocument();
  });
});
