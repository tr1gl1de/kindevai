// Passkey sign-in in the browser (KIN-150). The server sends WebAuthn options as JSON with base64url binary fields
// ({"publicKey": PublicKeyCredentialRequestOptions}); these helpers turn them into what navigator.credentials.get()
// takes and the resulting credential back into JSON, without relying on the newer parse…FromJSON()/toJSON() APIs.

export function base64urlToBuffer(s: string): ArrayBuffer {
  const b64 = s.replace(/-/g, "+").replace(/_/g, "/") + "===".slice((s.length + 3) % 4);
  const bin = atob(b64);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out.buffer;
}

export function bufferToBase64url(buf: ArrayBuffer | ArrayBufferView): string {
  // isView rather than instanceof ArrayBuffer: buffers may come from another realm (iframes, test environments).
  const bytes = ArrayBuffer.isView(buf) ? new Uint8Array(buf.buffer, buf.byteOffset, buf.byteLength) : new Uint8Array(buf);
  let bin = "";
  for (const b of bytes) bin += String.fromCharCode(b);
  return btoa(bin).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

interface RequestOptionsJSON {
  challenge: string;
  timeout?: number;
  rpId?: string;
  allowCredentials?: { type: "public-key"; id: string; transports?: AuthenticatorTransport[] }[];
  userVerification?: UserVerificationRequirement;
}

/** The server's {"publicKey": …} request options as navigator.credentials.get() takes them. */
export function decodeRequestOptions(options: { publicKey: RequestOptionsJSON }): PublicKeyCredentialRequestOptions {
  const o = options.publicKey;
  return {
    challenge: base64urlToBuffer(o.challenge),
    timeout: o.timeout,
    rpId: o.rpId,
    userVerification: o.userVerification,
    allowCredentials: (o.allowCredentials ?? []).map((c) => ({ ...c, id: base64urlToBuffer(c.id) })),
  };
}

/** An assertion as JSON for POST /api/auth/passkeys/login/finish (the shape of PublicKeyCredential.toJSON()). */
export function encodeAssertion(cred: PublicKeyCredential) {
  const r = cred.response as AuthenticatorAssertionResponse;
  return {
    id: cred.id,
    rawId: bufferToBase64url(cred.rawId),
    type: cred.type,
    authenticatorAttachment: cred.authenticatorAttachment ?? undefined,
    clientExtensionResults: cred.getClientExtensionResults(),
    response: {
      clientDataJSON: bufferToBase64url(r.clientDataJSON),
      authenticatorData: bufferToBase64url(r.authenticatorData),
      signature: bufferToBase64url(r.signature),
      userHandle: r.userHandle ? bufferToBase64url(r.userHandle) : undefined,
    },
  };
}

/** Whether this browser can use passkeys at all (secure context with WebAuthn). */
export function passkeysSupported(): boolean {
  return typeof window !== "undefined" && typeof window.PublicKeyCredential === "function" && !!navigator.credentials?.get;
}

/** Whether the browser offers passkeys in the login field's autofill (conditional mediation). */
export async function conditionalMediationAvailable(): Promise<boolean> {
  if (!passkeysSupported()) return false;
  const pkc = window.PublicKeyCredential as typeof PublicKeyCredential & {
    isConditionalMediationAvailable?: () => Promise<boolean>;
  };
  try {
    return (await pkc.isConditionalMediationAvailable?.()) ?? false;
  } catch {
    return false;
  }
}

/** True for the browser's "the user closed the dialog / no passkey picked / aborted" outcomes, which need no message. */
export function isPasskeyCancel(err: unknown): boolean {
  return err instanceof DOMException && (err.name === "NotAllowedError" || err.name === "AbortError");
}
