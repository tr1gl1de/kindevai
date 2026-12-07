// Passkey sign-in in the browser (KIN-150): conditional mediation (autofill) and user-cancel detection. Encoding of
// options and assertions is shared with step-up in ./webauthn.ts.
import { webauthnSupported } from "./webauthn";

/** Whether the browser offers passkeys in the login field's autofill (conditional mediation). */
export async function conditionalMediationAvailable(): Promise<boolean> {
  if (!webauthnSupported()) return false;
  const pkc = globalThis.PublicKeyCredential as typeof PublicKeyCredential & {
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
