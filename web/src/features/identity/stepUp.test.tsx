import { QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { useEffect, useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createQueryClient } from "../../app/queryClient";
import { apiError, json, server } from "../../test/msw";
import { expectAccessible, fill, renderWithI18n } from "../../test/render";
import { TelegramContext } from "../telegram/TelegramContext";
import type { TelegramLaunch } from "../telegram/webapp";
import { StepUpDialog } from "./StepUpDialog";
import { keys } from "./api";

const action = "Open a terminal on machine build-01";

afterEach(() => {
  vi.unstubAllGlobals();
});

/** Installs a fake WebAuthn API: PublicKeyCredential exists and navigator.credentials.get is get. */
function stubWebAuthn(get: (o: CredentialRequestOptions) => Promise<unknown>) {
  vi.stubGlobal("PublicKeyCredential", function PublicKeyCredential() {});
  Object.defineProperty(navigator, "credentials", { value: { get }, configurable: true });
}

/** An assertion as a browser returns it (without toJSON, so the dialog's own encoding is used). */
function fakeAssertion(o: CredentialRequestOptions) {
  expect(o.publicKey).toBeDefined();
  const bytes = (...b: number[]) => new Uint8Array(b).buffer;
  return {
    id: "cred",
    rawId: bytes(9, 9),
    type: "public-key",
    authenticatorAttachment: "platform",
    getClientExtensionResults: () => ({}),
    response: { clientDataJSON: bytes(1), authenticatorData: bytes(2), signature: bytes(3), userHandle: null },
  };
}

/** Launch data as the Telegram Mini App has it (KIN-456: the app knows it runs inside Telegram from it). */
const miniApp: TelegramLaunch = { initData: "query_id=1&user=%7B%7D&hash=abc", startParam: "", languageCode: "en" };

function renderDialog(methods?: string[], locale: "en" | "ru" = "en", telegram: TelegramLaunch | null = null) {
  const onGranted = vi.fn<() => void>();
  const onCancel = vi.fn<() => void>();
  const client = createQueryClient();
  client.setQueryData(keys.me, { id: "u1", login: "alice", role: "owner", mustChangePassword: false });
  const r = renderWithI18n(
    <TelegramContext.Provider value={telegram}>
      <QueryClientProvider client={client}>
        <StepUpDialog scope="terminal:r1" action={action} methods={methods} onGranted={onGranted} onCancel={onCancel} pollMs={20} />
      </QueryClientProvider>
    </TelegramContext.Provider>,
    locale,
  );
  return { onGranted, onCancel, r };
}

describe("step-up dialog", () => {
  it("confirms with the password", async () => {
    let body: unknown;
    server.use(
      http.post("/api/auth/step-up", async ({ request }) => {
        body = await request.json();
        return json({ status: "granted", scope: "terminal:r1", method: "password", expiresAt: "2026-12-07T10:05:00Z" });
      }),
    );
    const { onGranted, r } = renderDialog(["password", "telegram"]);
    const { container } = await r;
    const user = userEvent.setup();
    const dialog = await screen.findByRole("alertdialog", { name: "Confirm it’s you" });
    expect(dialog).toHaveAccessibleDescription(/Open a terminal on machine build-01/);
    await expectAccessible(container.ownerDocument.body);
    await fill(user, screen.getByLabelText("Your password"), "correct horse battery");
    await user.click(screen.getByRole("button", { name: "Confirm with password" }));
    await waitFor(() => expect(onGranted).toHaveBeenCalledOnce());
    expect(body).toEqual({ method: "password", scope: "terminal:r1", password: "correct horse battery" });
  });

  it("explains a wrong password next to the field", async () => {
    server.use(http.post("/api/auth/step-up", () => apiError(403, "invalid_password")));
    const { onGranted } = renderDialog(["password"]);
    const user = userEvent.setup();
    await fill(user, await screen.findByLabelText("Your password"), "nope");
    await user.click(screen.getByRole("button", { name: "Confirm with password" }));
    await waitFor(() => expect(screen.getByLabelText("Your password")).toHaveAccessibleDescription(/Wrong password/));
    expect(screen.getByLabelText("Your password")).toHaveValue("nope");
    expect(onGranted).not.toHaveBeenCalled();
    expect(screen.queryByRole("button", { name: /Telegram/ })).not.toBeInTheDocument();
  });

  it("waits for the Telegram confirmation", async () => {
    let polls = 0;
    let started: unknown;
    server.use(
      http.post("/api/auth/step-up", async ({ request }) => {
        started = await request.json();
        return json({ status: "pending", id: "c1", scope: "terminal:r1", method: "telegram", expiresAt: new Date(Date.now() + 120_000).toISOString() }, 202);
      }),
      http.get("/api/auth/step-up/c1", () => {
        polls++;
        return json({ status: polls < 2 ? "pending" : "granted", id: "c1", scope: "terminal:r1", method: "telegram", expiresAt: "2026-12-07T10:05:00Z" });
      }),
    );
    const { onGranted } = renderDialog(["telegram"], "ru");
    const user = userEvent.setup();
    expect(screen.queryByLabelText("Ваш пароль")).not.toBeInTheDocument(); // password-less account
    await user.click(await screen.findByRole("button", { name: "Отправить подтверждение в Telegram" }));
    expect(await screen.findByText(/Нажмите «Подтвердить»/)).toHaveRole("status");
    await waitFor(() => expect(onGranted).toHaveBeenCalledOnce());
    expect(started).toEqual({ method: "telegram", scope: "terminal:r1", lang: "ru" });
  });

  // KIN-442 review: the shell's prompt gets a new onGranted on every render; the Telegram poll must keep its pace.
  it("keeps polling Telegram while its owner re-renders with a new onGranted", async () => {
    server.use(
      http.post("/api/auth/step-up", () =>
        json({ status: "pending", id: "c2", scope: "terminal:r1", method: "telegram", expiresAt: new Date(Date.now() + 120_000).toISOString() }, 202)),
      http.get("/api/auth/step-up/c2", () => json({ status: "granted", id: "c2", scope: "terminal:r1", method: "telegram", expiresAt: "2026-12-07T10:05:00Z" })),
    );
    const granted = vi.fn<(n: number) => void>();
    function Churning() {
      const [n, setN] = useState(0);
      useEffect(() => {
        const timer = setInterval(() => setN((x) => x + 1), 5);
        return () => clearInterval(timer);
      }, []);
      return <StepUpDialog scope="terminal:r1" action={action} methods={["telegram"]} onGranted={() => granted(n)} onCancel={() => {}} pollMs={60} />;
    }
    const client = createQueryClient();
    client.setQueryData(keys.me, { id: "u1", login: "alice", role: "owner", mustChangePassword: false });
    renderWithI18n(<QueryClientProvider client={client}><Churning /></QueryClientProvider>);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Send confirmation to Telegram" }));
    await waitFor(() => expect(granted).toHaveBeenCalledOnce());
    expect(granted.mock.calls[0]![0]).toBeGreaterThan(0); // the latest callback, not the first one
  });

  it("offers a retry after a denial in Telegram", async () => {
    server.use(
      http.post("/api/auth/step-up", () =>
        json({ status: "pending", id: "c2", scope: "terminal:r1", method: "telegram", expiresAt: new Date(Date.now() + 120_000).toISOString() }, 202),
      ),
      http.get("/api/auth/step-up/c2", () => json({ status: "denied", id: "c2", scope: "terminal:r1", method: "telegram", expiresAt: "x" })),
    );
    const { onGranted } = renderDialog(["telegram"]);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Send confirmation to Telegram" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/denied in Telegram/);
    expect(screen.getByRole("button", { name: "Send a new confirmation" })).toBeEnabled();
    expect(onGranted).not.toHaveBeenCalled();
  });

  it("confirms with a passkey first when the browser supports it", async () => {
    const bodies: unknown[] = [];
    server.use(
      http.post("/api/auth/step-up", async ({ request }) => {
        const b = (await request.json()) as Record<string, unknown>;
        bodies.push(b);
        if (!b.challengeId)
          return json({
            status: "pending",
            id: "ch1",
            scope: "terminal:r1",
            method: "passkey",
            expiresAt: "2026-12-07T10:02:00Z",
            options: { publicKey: { challenge: "AQID", rpId: "kd.example.com", userVerification: "required", allowCredentials: [{ type: "public-key", id: "BAUG" }] } },
          });
        return json({ status: "granted", scope: "terminal:r1", method: "passkey", expiresAt: "2026-12-07T10:05:00Z" });
      }),
    );
    const get = vi.fn<(o: CredentialRequestOptions) => Promise<unknown>>(async (o) => fakeAssertion(o));
    stubWebAuthn(get);
    const { onGranted, r } = renderDialog(["passkey", "password", "telegram"]);
    const { container } = await r;
    const user = userEvent.setup();
    const passkey = await screen.findByRole("button", { name: "Use a passkey" });
    // The passkey comes first and is the primary action; the password stays as another way.
    const buttons = screen.getAllByRole("button");
    expect(buttons[0]).toBe(passkey);
    expect(passkey).toHaveClass("primary");
    expect(screen.getByRole("button", { name: "Confirm with password" })).not.toHaveClass("primary");
    await expectAccessible(container.ownerDocument.body);
    await user.click(passkey);
    await waitFor(() => expect(onGranted).toHaveBeenCalledOnce());
    const pk = get.mock.calls[0]?.[0].publicKey;
    if (!pk) throw new Error("navigator.credentials.get was not called with publicKey options");
    expect(pk.userVerification).toBe("required");
    expect(new Uint8Array(pk.challenge as ArrayBuffer)).toEqual(new Uint8Array([1, 2, 3]));
    expect(new Uint8Array(pk.allowCredentials?.[0]?.id as ArrayBuffer)).toEqual(new Uint8Array([4, 5, 6]));
    expect(bodies[0]).toEqual({ method: "passkey", scope: "terminal:r1" });
    expect(bodies[1]).toMatchObject({ method: "passkey", scope: "terminal:r1", challengeId: "ch1", credential: { id: "cred", type: "public-key" } });
  });

  it("explains a closed passkey prompt and keeps the other ways", async () => {
    server.use(
      http.post("/api/auth/step-up", () =>
        json({ status: "pending", id: "ch1", scope: "terminal:r1", method: "passkey", expiresAt: "x", options: { publicKey: { challenge: "AQID" } } }),
      ),
    );
    stubWebAuthn(async () => {
      throw new DOMException("closed", "NotAllowedError");
    });
    const { onGranted } = renderDialog(["passkey", "telegram"], "ru");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Подтвердить ключом доступа" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/Окно ключа доступа закрыто/);
    expect(screen.getByRole("button", { name: "Отправить подтверждение в Telegram" })).toBeEnabled();
    expect(onGranted).not.toHaveBeenCalled();
  });

  it("reports a passkey the server refused", async () => {
    server.use(
      http.post("/api/auth/step-up", async ({ request }) => {
        const b = (await request.json()) as Record<string, unknown>;
        if (!b.challengeId)
          return json({ status: "pending", id: "ch1", scope: "terminal:r1", method: "passkey", expiresAt: "x", options: { publicKey: { challenge: "AQID" } } });
        return apiError(403, "passkey_invalid");
      }),
    );
    stubWebAuthn(async (o) => fakeAssertion(o));
    renderDialog(["passkey"]);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Use a passkey" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/could not confirm the action/);
  });

  it("hides the passkey where WebAuthn is missing, e.g. in the Telegram WebView", async () => {
    vi.stubGlobal("PublicKeyCredential", undefined);
    renderDialog(["passkey", "telegram"]);
    expect(await screen.findByRole("button", { name: "Send confirmation to Telegram" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Use a passkey" })).not.toBeInTheDocument();
  });

  it("explains that only a passkey is set up when this browser cannot use it", async () => {
    vi.stubGlobal("PublicKeyCredential", undefined);
    renderDialog(["passkey"]);
    expect(await screen.findByRole("alert")).toHaveTextContent(/No way to confirm this action/);
  });

  it("does not go on when it was cancelled before the server answered", async () => {
    let answer: () => void = () => {};
    const asked = new Promise<void>((seen) => {
      server.use(
        http.post("/api/auth/step-up", async () => {
          seen();
          await new Promise<void>((go) => (answer = go));
          return json({ status: "granted", scope: "terminal:r1", method: "password", expiresAt: "2026-12-07T10:05:00Z" });
        }),
      );
    });
    const { onGranted, r } = renderDialog(["password"]);
    const { unmount } = await r;
    const user = userEvent.setup();
    await fill(user, screen.getByLabelText("Your password"), "secret-enough");
    await user.keyboard("{Enter}");
    await asked;
    const done = vi.spyOn(Response.prototype, "text");
    unmount(); // what the owner of the dialog does on Cancel
    answer();
    await waitFor(() => expect(done).toHaveBeenCalled());
    await new Promise((later) => setTimeout(later, 0));
    expect(onGranted).not.toHaveBeenCalled();
    done.mockRestore();
  });

  // KIN-456 (spike KIN-444): every Telegram webview refuses a passkey for our RP ID, although WebAuthn is present there.
  it("in a browser offers the passkey first, then the password, then Telegram", async () => {
    stubWebAuthn(async (o) => fakeAssertion(o));
    renderDialog(["passkey", "password", "telegram"]);
    const passkey = await screen.findByRole("button", { name: "Use a passkey" });
    const password = screen.getByRole("button", { name: "Confirm with password" });
    const telegram = screen.getByRole("button", { name: "Send confirmation to Telegram" });
    expect(passkey).toHaveClass("primary");
    expect(passkey.compareDocumentPosition(password) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(password.compareDocumentPosition(telegram) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it("inside the Telegram Mini App offers Telegram first, then the password, and never the passkey", async () => {
    const get = vi.fn<(o: CredentialRequestOptions) => Promise<unknown>>();
    stubWebAuthn(get); // WebAuthn exists in the webview, yet every ceremony fails there
    const { r } = renderDialog(["passkey", "password", "telegram"], "en", miniApp);
    const { container } = await r;
    const telegram = await screen.findByRole("button", { name: "Send confirmation to Telegram" });
    const password = screen.getByRole("button", { name: "Confirm with password" });
    expect(screen.queryByRole("button", { name: "Use a passkey" })).not.toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Confirm with a passkey" })).not.toBeInTheDocument();
    expect(telegram).toHaveClass("primary");
    expect(password).not.toHaveClass("primary");
    expect(telegram.compareDocumentPosition(password) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.getByText("Or enter your password:")).toBeInTheDocument();
    expect(screen.queryByText("Or confirm in Telegram:")).not.toBeInTheDocument();
    await expectAccessible(container.ownerDocument.body);
    expect(get).not.toHaveBeenCalled();
  });

  it("inside the Telegram Mini App says a passkey works in a browser when it is the only way", async () => {
    stubWebAuthn(async (o) => fakeAssertion(o));
    renderDialog(["passkey"], "ru", miniApp);
    expect(await screen.findByRole("alert")).toHaveTextContent(/Ключ доступа не работает внутри Telegram/);
    expect(screen.queryByRole("button", { name: "Подтвердить ключом доступа" })).not.toBeInTheDocument();
  });

  it("inside the Telegram Mini App points to a browser for a listed passkey even where the webview lacks WebAuthn", async () => {
    vi.stubGlobal("PublicKeyCredential", undefined);
    renderDialog(["passkey"], "en", miniApp);
    expect(await screen.findByRole("alert")).toHaveTextContent(/A passkey does not work inside Telegram/);
  });

  it("fails closed with an explanation when no method is available", async () => {
    server.use(http.get("/api/auth/step-up", () => json({ methods: [] })));
    const { onCancel } = renderDialog();
    const user = userEvent.setup();
    expect(await screen.findByRole("alert")).toHaveTextContent(/Link Telegram on the Security page/);
    expect(screen.queryByRole("button", { name: /Confirm with/ })).not.toBeInTheDocument();
    await user.keyboard("{Escape}");
    expect(onCancel).toHaveBeenCalled();
  });
});
