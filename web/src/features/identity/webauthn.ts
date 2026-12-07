/**
 * Browser side of WebAuthn assertions (passkey step-up, KIN-152; reusable for passkey sign-in). The server sends
 * request options as JSON with base64url binary fields and expects the PublicKeyCredential back as JSON
 * (the shape of PublicKeyCredential.toJSON()). Native JSON helpers are used where the browser has them.
 */

/** Whether this browser can use passkeys at all (the Telegram Mini App WebView may not). */
export function webauthnSupported(): boolean {
  return (
    typeof globalThis.PublicKeyCredential === "function" &&
    typeof navigator !== "undefined" &&
    typeof navigator.credentials?.get === "function"
  );
}


export function fromB64url(s: string): ArrayBuffer {
  const b64 = s.replace(/-/g, "+").replace(/_/g, "/") + "===".slice((s.length + 3) % 4);
  const bin = atob(b64);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out.buffer;
}

export function toB64url(b: ArrayBuffer | ArrayBufferView | null | undefined): string | undefined {
  if (!b) return undefined;
  // isView rather than instanceof ArrayBuffer: buffers may come from another realm (iframes, test environments).
  const bytes = ArrayBuffer.isView(b) ? new Uint8Array(b.buffer, b.byteOffset, b.byteLength) : new Uint8Array(b);
  let bin = "";
  for (const x of bytes) bin += String.fromCharCode(x);
  return btoa(bin).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

interface RequestOptionsJSON {
  challenge: string;
  rpId?: string;
  timeout?: number;
  userVerification?: UserVerificationRequirement;
  allowCredentials?: { type: "public-key"; id: string; transports?: AuthenticatorTransport[] }[];
}

/** Decodes the server's {publicKey: …} JSON into options for navigator.credentials.get(). */
export function requestOptionsFromJSON(options: unknown): PublicKeyCredentialRequestOptions {
  const pk = (options as { publicKey?: RequestOptionsJSON } | null)?.publicKey;
  if (!pk || typeof pk.challenge !== "string") throw new Error("invalid passkey request options");
  return {
    challenge: fromB64url(pk.challenge),
    rpId: pk.rpId,
    timeout: pk.timeout,
    userVerification: pk.userVerification,
    allowCredentials: pk.allowCredentials?.map((c) => ({ type: c.type, id: fromB64url(c.id), transports: c.transports })),
  };
}

interface AssertionLike {
  id: string;
  rawId: ArrayBuffer;
  type: string;
  authenticatorAttachment?: string | null;
  getClientExtensionResults?: () => unknown;
  toJSON?: () => unknown;
  response: {
    clientDataJSON: ArrayBuffer;
    authenticatorData: ArrayBuffer;
    signature: ArrayBuffer;
    userHandle?: ArrayBuffer | null;
  };
}

/** Encodes an assertion credential as JSON for the server. */
export function assertionToJSON(c: AssertionLike): unknown {
  if (typeof c.toJSON === "function") return c.toJSON();
  return {
    id: c.id,
    rawId: toB64url(c.rawId),
    type: c.type,
    authenticatorAttachment: c.authenticatorAttachment ?? undefined,
    clientExtensionResults: c.getClientExtensionResults?.() ?? {},
    response: {
      clientDataJSON: toB64url(c.response.clientDataJSON),
      authenticatorData: toB64url(c.response.authenticatorData),
      signature: toB64url(c.response.signature),
      userHandle: toB64url(c.response.userHandle),
    },
  };
}

/**
 * Asks the authenticator for an assertion; rejects with the browser's DOMException (NotAllowedError = closed).
 * mediation "conditional" (KIN-150 sign-in) waits for the user to pick a passkey from the login field's autofill.
 */
export async function getAssertion(options: unknown, signal?: AbortSignal, mediation?: CredentialMediationRequirement): Promise<unknown> {
  const cred = await navigator.credentials.get({ publicKey: requestOptionsFromJSON(options), signal, mediation });
  if (!cred) throw new DOMException("no credential", "NotAllowedError");
  return assertionToJSON(cred as unknown as AssertionLike);
}
