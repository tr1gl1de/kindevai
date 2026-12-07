import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from "vitest";
import type { Me } from "../../api/types";
import { apiError, json, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";
import { base64urlToBuffer, bufferToBase64url } from "./passkey";

const alice: Me = { id: "u2", login: "alice", role: "user", mustChangePassword: false };
const CHALLENGE = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8";

const bytes = (...b: number[]) => new Uint8Array(b).buffer;

/** What navigator.credentials.get() resolves to for a passkey (only what encodeAssertion reads). */
function fakeCredential() {
  return {
    id: "AQID",
    rawId: bytes(1, 2, 3),
    type: "public-key",
    authenticatorAttachment: "platform",
    getClientExtensionResults: () => ({}),
    response: {
      clientDataJSON: bytes(4),
      authenticatorData: bytes(5),
      signature: bytes(0xfb, 0xff),
      userHandle: bytes(6),
    },
  };
}

let get: Mock<(opts: CredentialRequestOptions) => Promise<unknown>>;
let conditional = false;

beforeEach(() => {
  conditional = false;
  get = vi.fn<(opts: CredentialRequestOptions) => Promise<unknown>>();
  vi.stubGlobal(
    "PublicKeyCredential",
    Object.assign(function PublicKeyCredential() {}, { isConditionalMediationAvailable: () => Promise.resolve(conditional) }),
  );
  Object.defineProperty(navigator, "credentials", { value: { get }, configurable: true });
});

afterEach(() => {
  vi.unstubAllGlobals();
  Reflect.deleteProperty(navigator, "credentials");
});

function passkeyServer() {
  const finished: unknown[] = [];
  let signedIn = false;
  server.use(
    http.get("/api/auth/methods", () => json({ password: true, telegram: null, passkey: true })),
    http.get("/api/auth/me", () => (signedIn ? json(alice) : apiError(401, "unauthenticated"))),
    http.post("/api/auth/passkeys/login/begin", () =>
      json({ challengeId: "ch-1", options: { publicKey: { challenge: CHALLENGE, rpId: "kd.example.com", userVerification: "required" } } }),
    ),
    http.post("/api/auth/passkeys/login/finish", async ({ request }) => {
      finished.push(await request.json());
      signedIn = true;
      return json({ user: alice });
    }),
  );
  return finished;
}

describe("passkey sign-in (KIN-150)", () => {
  it("round-trips base64url", () => {
    const buf = base64urlToBuffer(CHALLENGE);
    expect(buf.byteLength).toBe(32);
    expect(bufferToBase64url(buf)).toBe(CHALLENGE);
    expect(bufferToBase64url(bytes(0xfb, 0xff))).toBe("-_8");
  });

  it("offers no passkey where the server does not allow it", async () => {
    await renderApp("/", "en");
    expect(await screen.findByRole("heading", { level: 1, name: "Sign in" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Sign in with a passkey" })).not.toBeInTheDocument();
    expect(screen.getByLabelText("Login")).toHaveAttribute("autocomplete", "username");
  });

  it("signs in with the passkey button", async () => {
    const finished = passkeyServer();
    get.mockResolvedValue(fakeCredential());
    const { container } = await renderApp("/", "en");
    const button = await screen.findByRole("button", { name: "Sign in with a passkey" });
    expect(screen.getByLabelText("Login")).toHaveAttribute("autocomplete", "username webauthn");
    await expectAccessible(container);
    await userEvent.setup().click(button);
    expect(await screen.findByRole("heading", { level: 1, name: "Overview" })).toBeInTheDocument();
    const opts = get.mock.calls[0]![0];
    expect(opts.mediation).toBeUndefined();
    expect(bufferToBase64url(opts.publicKey!.challenge as ArrayBuffer)).toBe(CHALLENGE);
    expect(opts.publicKey!.allowCredentials).toEqual([]);
    expect(finished).toEqual([
      {
        challengeId: "ch-1",
        credential: {
          id: "AQID",
          rawId: "AQID",
          type: "public-key",
          authenticatorAttachment: "platform",
          clientExtensionResults: {},
          response: { clientDataJSON: "BA", authenticatorData: "BQ", signature: "-_8", userHandle: "Bg" },
        },
      },
    ]);
  });

  it("signs in from the login field's autofill (RU)", async () => {
    conditional = true;
    const finished = passkeyServer();
    get.mockResolvedValue(fakeCredential());
    await renderApp("/", "ru");
    expect(await screen.findByRole("heading", { level: 1, name: "Обзор" })).toBeInTheDocument();
    expect(get.mock.calls[0]![0].mediation).toBe("conditional");
    expect(finished).toHaveLength(1);
  });

  it("explains a refused passkey and stays quiet when the user cancels", async () => {
    passkeyServer();
    server.use(http.post("/api/auth/passkeys/login/finish", () => apiError(401, "passkey_invalid")));
    get.mockResolvedValueOnce(fakeCredential());
    await renderApp("/", "en");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Sign in with a passkey" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("This passkey could not be used to sign in.");

    get.mockRejectedValueOnce(new DOMException("cancelled", "NotAllowedError"));
    await user.click(screen.getByRole("button", { name: "Sign in with a passkey" }));
    await waitFor(() => expect(get).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(screen.queryByRole("alert")).not.toBeInTheDocument());
  });

  it("does not retry the autofill request after a refusal it cannot fix (no loop against the rate limit)", async () => {
    conditional = true;
    passkeyServer();
    let begins = 0;
    server.use(
      http.post("/api/auth/passkeys/login/begin", () => {
        begins++;
        return apiError(429, "rate_limited");
      }),
    );
    await renderApp("/", "en");
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    await new Promise((r) => setTimeout(r, 300)); // a loop would have called begin again by now
    expect(begins).toBe(1);
    expect(get).not.toHaveBeenCalled();
  });
});
