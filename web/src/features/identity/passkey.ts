/** True for the browser's "the user closed the dialog / aborted" outcomes, which need no message. */
export function isPasskeyCancel(err: unknown): boolean {
  return err instanceof DOMException && (err.name === "NotAllowedError" || err.name === "AbortError");
}
