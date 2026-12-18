// KIN-151: Account → Security — passkeys (list, add, rename, revoke), Telegram link and the password (change/remove).
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from "vitest";
import type { Me, OwnPasskey, PasskeyList } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";

const CHALLENGE = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8";
const bytes = (...b: number[]) => new Uint8Array(b).buffer;

const laptop: OwnPasskey = {
  id: "pk1", name: "Work laptop", transports: ["internal"], backedUp: false, createdAt: "2026-12-01T10:00:00Z",
  lastUsedAt: "2026-12-06T09:00:00Z", suspectedClone: false,
};
const phone: OwnPasskey = {
  id: "pk2", name: "iPhone", transports: ["hybrid"], backedUp: true, createdAt: "2026-12-02T10:00:00Z", lastUsedAt: null,
  suspectedClone: true,
};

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

/** A small stateful passkeys API; returns what the browser sent to finish. */
function passkeysServer(initial: OwnPasskey[], extra: Partial<PasskeyList> = {}) {
  let list = [...initial];
  const finished: unknown[] = [];
  server.use(
    http.get("/api/auth/me", () => json<Me>({ ...owner, hasPassword: true })),
    http.get("/api/auth/passkeys", () => json<PasskeyList>({ passkeys: list, max: 10, available: true, ...extra })),
    http.post("/api/auth/passkeys/register/begin", () =>
      json({
        challengeId: "ch-1",
        options: {
          publicKey: {
            rp: { id: "kd.example.com", name: "Kindevai" },
            user: { id: "AQID", name: "owner", displayName: "owner" },
            challenge: CHALLENGE,
            pubKeyCredParams: [{ type: "public-key", alg: -7 }],
            excludeCredentials: [{ type: "public-key", id: "BAU" }],
            authenticatorSelection: { residentKey: "required", userVerification: "required" },
          },
        },
      }),
    ),
    http.post("/api/auth/passkeys/register/finish", async ({ request }) => {
      const body = (await request.json()) as { name: string };
      finished.push(body);
      list = [...list, { ...laptop, id: "pk9", name: body.name, lastUsedAt: null }];
      return new Response(null, { status: 201 });
    }),
    http.patch("/api/auth/passkeys/:id", async ({ params, request }) => {
      const { name } = (await request.json()) as { name: string };
      list = list.map((p) => (p.id === params.id ? { ...p, name } : p));
      return new Response(null, { status: 204 });
    }),
    http.delete("/api/auth/passkeys/:id", ({ params }) => {
      list = list.filter((p) => p.id !== params.id);
      return new Response(null, { status: 204 });
    }),
  );
  return finished;
}

function attestation() {
  return {
    id: "CQo", rawId: bytes(9, 10), type: "public-key", authenticatorAttachment: "platform",
    getClientExtensionResults: () => ({}),
    response: { clientDataJSON: bytes(1), attestationObject: bytes(2), getTransports: () => ["internal"] },
  };
}

describe("Security page (KIN-151)", () => {
  it("lists passkeys with their kind, dates and a suspected copy", async () => {
    passkeysServer([laptop, phone]);
    const { container } = await renderApp("/account/security", "en");
    expect(await screen.findByRole("heading", { level: 1, name: "Security" })).toBeInTheDocument();
    const list = await screen.findByRole("list", { name: "Your passkeys" });
    const [first, second] = within(list).getAllByRole("listitem");
    expect(first).toHaveTextContent("Work laptop");
    expect(first).toHaveTextContent("This device only");
    expect(first).toHaveTextContent(/last used/);
    expect(second).toHaveTextContent("Synced");
    expect(second).toHaveTextContent("Possible copy");
    expect(second).toHaveTextContent("not used yet");
    expect(second).toHaveTextContent("Remove it and add a new one.");
    // Sections follow the sign-in page's order: passkeys, Telegram, password.
    const headings = screen.getAllByRole("heading", { level: 2 }).map((h) => h.textContent);
    expect(headings.slice(0, 3)).toEqual(["Passkeys", "Telegram", "Change password"]);
    await expectAccessible(container);
  });

  it("adds a passkey under a chosen name, confirming identity with a step-up first when asked", async () => {
    const finished = passkeysServer([laptop]);
    let begins = 0;
    server.use(
      http.post("/api/auth/passkeys/register/begin", ({ request }) => {
        begins++;
        if (begins === 1) return json({ error: "reauth_required", message: "x", scope: "passkey:register" }, 403);
        return passkeysBegin(request);
      }),
      http.get("/api/auth/step-up", () => json({ methods: ["password"] })),
      http.post("/api/auth/step-up", () =>
        json({ status: "granted", scope: "passkey:register", method: "password", expiresAt: "2026-12-07T10:05:00Z" }),
      ),
    );
    create.mockResolvedValue(attestation());
    const { container } = await renderApp("/account/security", "en");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Add a passkey" }));
    const dialog = screen.getByRole("alertdialog", { name: "Add a passkey" });
    const name = within(dialog).getByLabelText("Passkey name");
    expect(name).toHaveFocus();
    await user.click(within(dialog).getByRole("button", { name: "Create passkey" }));
    expect(name).toHaveAccessibleDescription(/Enter a name for the passkey/);
    await fill(user, name, "Home desktop");
    await expectAccessible(container);
    await user.click(within(dialog).getByRole("button", { name: "Create passkey" }));

    // The server asked for a fresh confirmation: the step-up dialog, then the request again.
    const stepUp = await screen.findByRole("alertdialog");
    await fill(user, await within(stepUp).findByLabelText(/password/i), "correct horse battery");
    await user.click(within(stepUp).getByRole("button", { name: "Confirm with password" }));

    await expectStatus("Passkey “Home desktop” added. You can sign in with it now.");
    expect(begins).toBe(2);
    const opts = create.mock.calls[0]![0].publicKey!;
    expect(new Uint8Array(opts.user.id as ArrayBuffer)).toEqual(new Uint8Array([1, 2, 3]));
    expect(new Uint8Array(opts.excludeCredentials![0]!.id as ArrayBuffer)).toEqual(new Uint8Array([4, 5]));
    expect(finished).toEqual([
      {
        challengeId: "ch-1",
        name: "Home desktop",
        credential: {
          id: "CQo", rawId: "CQo", type: "public-key", authenticatorAttachment: "platform", clientExtensionResults: {},
          response: { clientDataJSON: "AQ", attestationObject: "Ag", transports: ["internal"] },
        },
      },
    ]);
    expect(await screen.findByText("Home desktop")).toBeInTheDocument();
  });

  it("says so quietly when the browser dialog is closed, and explains a passkey this device already has", async () => {
    passkeysServer([laptop]);
    create.mockRejectedValueOnce(new DOMException("closed", "NotAllowedError"));
    create.mockRejectedValueOnce(new DOMException("exists", "InvalidStateError"));
    await renderApp("/account/security", "en");
    const user = userEvent.setup();
    for (const _ of [1, 2]) {
      await user.click(await screen.findByRole("button", { name: "Add a passkey" }));
      await fill(user, screen.getByLabelText("Passkey name"), "Laptop");
      await user.click(screen.getByRole("button", { name: "Create passkey" }));
      await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    }
    expect(screen.getByRole("alert")).toHaveTextContent("This device already has a passkey for your account.");
    expect(screen.getByRole("button", { name: "Add a passkey" })).toHaveFocus();
  });

  it("renames and removes a passkey, naming it in the confirmation", async () => {
    passkeysServer([laptop, phone]);
    await renderApp("/account/security", "en");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Rename passkey Work laptop" }));
    const rename = screen.getByRole("alertdialog", { name: "Rename passkey “Work laptop”" });
    const field = within(rename).getByLabelText("Passkey name");
    expect(field).toHaveValue("Work laptop");
    await user.clear(field);
    await fill(user, field, "Old laptop");
    await user.click(within(rename).getByRole("button", { name: "Save name" }));
    await expectStatus("Passkey renamed to “Old laptop”.");

    await user.click(await screen.findByRole("button", { name: "Remove passkey iPhone" }));
    const confirm = screen.getByRole("alertdialog", { name: "Remove passkey “iPhone”?" });
    expect(within(confirm).getByRole("button", { name: "Keep passkey" })).toHaveFocus();
    await user.click(within(confirm).getByRole("button", { name: "Remove" }));
    await expectStatus("Passkey “iPhone” removed.");
    await waitFor(() => expect(screen.queryByText("iPhone")).not.toBeInTheDocument());
    expect(screen.getByRole("button", { name: "Add a passkey" })).toHaveFocus();
  });

  it("confirms with a step-up before removing a passkey from the Mini App, then removes it", async () => {
    passkeysServer([laptop, phone]);
    let deletes = 0;
    server.use(
      // KIN-177: a Telegram Mini App session needs a fresh step-up grant to remove a passkey.
      http.delete("/api/auth/passkeys/:id", () => {
        deletes++;
        if (deletes === 1) return json({ error: "step_up_required", message: "x", scope: "passkey:revoke", methods: ["password"] }, 403);
        return new Response(null, { status: 204 });
      }),
      http.get("/api/auth/step-up", () => json({ methods: ["password"] })),
      http.post("/api/auth/step-up", () =>
        json({ status: "granted", scope: "passkey:revoke", method: "password", expiresAt: "2026-12-07T10:05:00Z" }),
      ),
    );
    await renderApp("/account/security", "en");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Remove passkey iPhone" }));
    await user.click(within(screen.getByRole("alertdialog", { name: "Remove passkey “iPhone”?" })).getByRole("button", { name: "Remove" }));

    const stepUp = await screen.findByRole("alertdialog");
    expect(stepUp).toHaveTextContent("Changing the passkeys of your account");
    await fill(user, await within(stepUp).findByLabelText(/password/i), "correct horse battery");
    await user.click(within(stepUp).getByRole("button", { name: "Confirm with password" }));

    await expectStatus("Passkey “iPhone” removed.");
    expect(deletes).toBe(2);
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("explains why the last sign-in method cannot be removed", async () => {
    passkeysServer([laptop]);
    server.use(http.delete("/api/auth/passkeys/:id", () => apiError(409, "last_sign_in_method")));
    await renderApp("/account/security", "en");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Remove passkey Work laptop" }));
    await user.click(screen.getByRole("button", { name: "Remove" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("This is your only way to sign in.");
  });

  it("hides adding where passkeys cannot work and says why", async () => {
    passkeysServer([], { available: false, unavailableReason: "insecure_origin" });
    await renderApp("/account/security", "en");
    expect(await screen.findByText("Passkeys need HTTPS. Open Kindevai at its https:// address.")).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "No passkeys yet" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Add a passkey" })).not.toBeInTheDocument();
  });

  it("detects a browser without WebAuthn", async () => {
    vi.unstubAllGlobals();
    passkeysServer([laptop]);
    await renderApp("/account/security", "en");
    expect(await screen.findByText(/This browser cannot create passkeys/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Add a passkey" })).not.toBeInTheDocument();
  });

  it("shows an error with a retry when the list does not load", async () => {
    passkeysServer([]);
    server.use(http.get("/api/auth/passkeys", () => apiError(500, "internal")));
    await renderApp("/account/security", "en");
    const section = await screen.findByRole("region", { name: "Passkeys" });
    expect(await within(section).findByRole("button", { name: "Try again" })).toBeInTheDocument();
  });
});

// KIN-456 (spike KIN-444): every Telegram webview refuses to create a passkey for our RP ID, although WebAuthn is there.
describe("passkeys inside the Telegram Mini App (KIN-456)", () => {
  const launch = { initData: "query_id=1&user=%7B%7D&hash=abc", startParam: "", languageCode: "en" };

  it("does not offer to add a passkey and says it works in a browser; existing ones stay manageable", async () => {
    passkeysServer([laptop]);
    const { container } = await renderApp("/account/security", "en", launch);
    const list = await screen.findByRole("list", { name: "Your passkeys" });
    expect(within(list).getByText("Work laptop")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Add a passkey" })).not.toBeInTheDocument();
    expect(screen.getByText(/Passkeys cannot be added inside Telegram/)).toBeInTheDocument();
    expect(screen.queryByText(/This browser cannot create passkeys/)).not.toBeInTheDocument();
    expect(within(list).getByRole("button", { name: /Rename/ })).toBeInTheDocument();
    await expectAccessible(container);
    expect(create).not.toHaveBeenCalled();
  });

  it("speaks Russian", async () => {
    passkeysServer([]);
    await renderApp("/account/security", "ru", launch);
    expect(await screen.findByText(/Ключ доступа нельзя добавить внутри Telegram/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Добавить ключ доступа" })).not.toBeInTheDocument();
  });

  it("in a browser still offers to add one", async () => {
    passkeysServer([]);
    await renderApp("/account/security", "en");
    expect(await screen.findByRole("button", { name: "Add a passkey" })).toBeInTheDocument();
    expect(screen.queryByText(/Passkeys cannot be added inside Telegram/)).not.toBeInTheDocument();
  });
});

describe("removing the password (KIN-151)", () => {
  it("is offered only while another way to sign in exists", async () => {
    passkeysServer([]);
    await renderApp("/account/security", "en");
    expect(await screen.findByText(/The password is your only way to sign in/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Remove password" })).not.toBeInTheDocument();
  });

  it("asks for the current password, then makes the account passwordless", async () => {
    passkeysServer([laptop]);
    server.use(http.get("/api/telegram/link", () => json({ configured: true, identity: { telegramId: "42", username: "ann", linkedAt: "2026-12-01T10:00:00Z" }, request: null })));
    let me: Me = { ...owner, hasPassword: true };
    const bodies: unknown[] = [];
    server.use(
      http.get("/api/auth/me", () => json(me)),
      http.delete("/api/auth/password", async ({ request }) => {
        const body = (await request.json()) as { currentPassword: string };
        bodies.push(body);
        if (body.currentPassword !== "correct horse battery") return apiError(401, "invalid_credentials", "currentPassword");
        me = { ...me, hasPassword: false };
        return new Response(null, { status: 204 });
      }),
    );
    const { container } = await renderApp("/account/security", "en");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Remove password" }));
    const dialog = screen.getByRole("alertdialog", { name: "Remove your password?" });
    const current = within(dialog).getByLabelText("Current password");
    expect(current).toHaveFocus();
    await expectAccessible(container);
    await fill(user, current, "nope");
    await user.click(within(dialog).getByRole("button", { name: "Remove password" }));
    expect(await within(dialog).findByLabelText("Current password")).toHaveAccessibleDescription("The current password is wrong.");
    await user.clear(current);
    await fill(user, current, "correct horse battery");
    await user.click(within(dialog).getByRole("button", { name: "Remove password" }));
    await expectStatus("Password removed. Other sessions were signed out.");
    expect(bodies).toHaveLength(2);
    // Now passwordless: the section offers setting a password, without a current one.
    expect(await screen.findByRole("heading", { level: 2, name: "Set a password" })).toBeInTheDocument();
    expect(screen.queryByLabelText("Current password")).not.toBeInTheDocument();
  });

  it("still offers the removal when the passkey list fails to load (the server keeps the guard)", async () => {
    passkeysServer([]);
    server.use(http.get("/api/auth/passkeys", () => apiError(500, "internal")));
    await renderApp("/account/security", "en");
    expect(await screen.findByRole("button", { name: "Remove password" })).toBeInTheDocument();
    expect(screen.queryByText(/The password is your only way to sign in/)).not.toBeInTheDocument();
  });

  it("reloads the account when the password was removed in another session", async () => {
    passkeysServer([laptop, phone]);
    let me: Me = { ...owner, hasPassword: true };
    server.use(
      http.get("/api/auth/me", () => json(me)),
      http.delete("/api/auth/password", () => {
        me = { ...me, hasPassword: false };
        return apiError(409, "password_not_set");
      }),
    );
    await renderApp("/account/security", "en");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Use passkeys only" }));
    const dialog = screen.getByRole("alertdialog", { name: "Sign in with passkeys only?" });
    await fill(user, within(dialog).getByLabelText("Current password"), "whatever");
    await user.keyboard("{Enter}");
    expect(await screen.findByRole("heading", { level: 2, name: "Set a password" })).toBeInTheDocument();
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  });

  it("speaks Russian", async () => {
    passkeysServer([laptop, phone]);
    const { container } = await renderApp("/account/security", "ru");
    expect(await screen.findByRole("heading", { level: 1, name: "Безопасность" })).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "Добавить ключ доступа" })).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "Входить только по ключам" })).toBeInTheDocument();
    expect(screen.getByText("Только на этом устройстве")).toBeInTheDocument();
    await expectAccessible(container);
  });
});

describe("passkey-only sign-in (KIN-443)", () => {
  it("is not offered with a single passkey and no Telegram, and says why", async () => {
    passkeysServer([laptop]);
    const { container } = await renderApp("/account/security", "en");
    expect(await screen.findByText(/Passkey-only sign-in needs at least two passkeys/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Use passkeys only" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Remove password" })).not.toBeInTheDocument();
    await expectAccessible(container);
  });

  it("is offered with two passkeys and turns on after the current password", async () => {
    passkeysServer([laptop, phone]);
    let me: Me = { ...owner, hasPassword: true };
    server.use(
      http.get("/api/auth/me", () => json(me)),
      http.delete("/api/auth/password", () => {
        me = { ...me, hasPassword: false };
        return new Response(null, { status: 204 });
      }),
    );
    const { container } = await renderApp("/account/security", "en");
    const user = userEvent.setup();
    expect(await screen.findByText(/You have two or more, so losing one device/)).toBeInTheDocument();
    await user.click(await screen.findByRole("button", { name: "Use passkeys only" }));
    const dialog = screen.getByRole("alertdialog", { name: "Sign in with passkeys only?" });
    expect(within(dialog).getByLabelText("Current password")).toHaveFocus();
    await expectAccessible(container);
    await fill(user, within(dialog).getByLabelText("Current password"), "correct horse battery");
    await user.click(within(dialog).getByRole("button", { name: "Use passkeys only" }));
    await expectStatus("Passkey-only sign-in is on. Other sessions were signed out.");
    expect(await screen.findByText(/Passkey-only sign-in is on: you sign in with your passkeys/)).toBeInTheDocument();
    // The password can come back (the server asks for a step-up then).
    expect(screen.getByRole("heading", { level: 2, name: "Set a password" })).toBeInTheDocument();
  });

  it("shows the server's refusal when a passkey went missing meanwhile", async () => {
    passkeysServer([laptop, phone]);
    server.use(http.delete("/api/auth/password", () => apiError(409, "passkey_only_needs_two")));
    await renderApp("/account/security", "en");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Use passkeys only" }));
    const dialog = screen.getByRole("alertdialog", { name: "Sign in with passkeys only?" });
    await fill(user, within(dialog).getByLabelText("Current password"), "correct horse battery");
    await user.keyboard("{Enter}");
    expect(await screen.findByRole("alert")).toHaveTextContent("Passkey-only sign-in needs at least two passkeys.");
    expect(screen.getByRole("button", { name: "Use passkeys only" })).toHaveFocus();
  });

  it("refuses removing one of the last two passkeys of a passkey-only account", async () => {
    passkeysServer([laptop, phone]);
    server.use(
      http.get("/api/auth/me", () => json<Me>({ ...owner, hasPassword: false })),
      http.delete("/api/auth/passkeys/:id", () => apiError(409, "passkey_only_needs_two")),
    );
    await renderApp("/account/security", "en");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Remove passkey Work laptop" }));
    await user.click(screen.getByRole("button", { name: "Remove" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Passkey-only sign-in needs at least two passkeys.");
  });

  it("warns a passkey-only account with a single passkey (after recovery)", async () => {
    passkeysServer([laptop]);
    server.use(http.get("/api/auth/me", () => json<Me>({ ...owner, hasPassword: false })));
    await renderApp("/account/security", "ru");
    expect(await screen.findByText(/У вас только один ключ доступа/)).toBeInTheDocument();
    expect(screen.getByText(/Включён вход только по ключам доступа/)).toBeInTheDocument();
  });
});

/** The default begin answer, reused by tests that override the handler. */
function passkeysBegin(_request: Request) {
  return json({
    challengeId: "ch-1",
    options: {
      publicKey: {
        rp: { id: "kd.example.com", name: "Kindevai" },
        user: { id: "AQID", name: "owner", displayName: "owner" },
        challenge: CHALLENGE,
        pubKeyCredParams: [{ type: "public-key", alg: -7 }],
        excludeCredentials: [{ type: "public-key", id: "BAU" }],
      },
    },
  });
}
