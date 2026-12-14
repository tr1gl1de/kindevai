// Browser side of passkey registration (KIN-151 Security page). Kept apart from ./webauthn.ts, which the sign-in page
// loads at start-up, so creation code ships only with the lazy Security page.
import { fromB64url, toB64url, webauthnSupported } from "./webauthn";

/** Whether this browser can also create passkeys. */
export function webauthnCreateSupported(): boolean {
  return webauthnSupported() && typeof navigator.credentials?.create === "function";
}

interface DescriptorJSON {
  type: "public-key";
  id: string;
  transports?: AuthenticatorTransport[];
}

interface CreationOptionsJSON {
  rp: PublicKeyCredentialRpEntity;
  user: { id: string; name: string; displayName: string };
  challenge: string;
  pubKeyCredParams: PublicKeyCredentialParameters[];
  timeout?: number;
  excludeCredentials?: DescriptorJSON[];
  authenticatorSelection?: AuthenticatorSelectionCriteria;
  attestation?: AttestationConveyancePreference;
}

/** Decodes the server's registration {publicKey: …} JSON into options for navigator.credentials.create(). */
export function creationOptionsFromJSON(options: unknown): PublicKeyCredentialCreationOptions {
  const pk = (options as { publicKey?: CreationOptionsJSON } | null)?.publicKey;
  if (!pk || typeof pk.challenge !== "string" || typeof pk.user?.id !== "string") throw new Error("invalid passkey creation options");
  return {
    rp: pk.rp,
    user: { id: fromB64url(pk.user.id), name: pk.user.name, displayName: pk.user.displayName },
    challenge: fromB64url(pk.challenge),
    pubKeyCredParams: pk.pubKeyCredParams,
    timeout: pk.timeout,
    excludeCredentials: pk.excludeCredentials?.map((c) => ({ type: c.type, id: fromB64url(c.id), transports: c.transports })),
    authenticatorSelection: pk.authenticatorSelection,
    attestation: pk.attestation,
  };
}

interface AttestationLike {
  id: string;
  rawId: ArrayBuffer;
  type: string;
  authenticatorAttachment?: string | null;
  getClientExtensionResults?: () => unknown;
  toJSON?: () => unknown;
  response: {
    clientDataJSON: ArrayBuffer;
    attestationObject: ArrayBuffer;
    getTransports?: () => string[];
  };
}

/** Encodes a new (attestation) credential as JSON for the server. */
export function attestationToJSON(c: AttestationLike): unknown {
  if (typeof c.toJSON === "function") return c.toJSON();
  return {
    id: c.id,
    rawId: toB64url(c.rawId),
    type: c.type,
    authenticatorAttachment: c.authenticatorAttachment ?? undefined,
    clientExtensionResults: c.getClientExtensionResults?.() ?? {},
    response: {
      clientDataJSON: toB64url(c.response.clientDataJSON),
      attestationObject: toB64url(c.response.attestationObject),
      transports: c.response.getTransports?.() ?? [],
    },
  };
}

/** Asks the authenticator to create a passkey; rejects with the browser's DOMException (NotAllowedError = closed). */
export async function createCredential(options: unknown, signal?: AbortSignal): Promise<unknown> {
  const cred = await navigator.credentials.create({ publicKey: creationOptionsFromJSON(options), signal });
  if (!cred) throw new DOMException("no credential", "NotAllowedError");
  return attestationToJSON(cred as unknown as AttestationLike);
}
