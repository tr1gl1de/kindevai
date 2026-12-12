import type { TFunction } from "i18next";
import { isApiError } from "../../api/client";
import { coreErrorMessage } from "../../ui/coreErrors";

/**
 * The sign-in page's message for a failed attempt (KIN-151): a rate limit names the time to try again (the server
 * sends Retry-After, the client turns it into retryAfterSec); everything else is the shared error text.
 */
export function signInError(t: TFunction, err: unknown, lng: string, now: Date = new Date()): string {
  if (isApiError(err, "rate_limited")) {
    const sec = Number(err.body?.retryAfterSec);
    if (sec > 0) {
      const at = new Date(now.getTime() + sec * 1000);
      return t("login.rateLimited", { time: at.toLocaleTimeString(lng, { hour: "2-digit", minute: "2-digit", second: "2-digit" }) });
    }
  }
  if (isApiError(err, "passkey_invalid")) return t("login.passkeyInvalid");
  if (isApiError(err, "passkeys_unavailable")) return t("login.passkeyUnavailable");
  return coreErrorMessage(t, err);
}

/** KIN-187: the server refused a one-time link itself (invalid, used, revoked, expired), not the network or server. */
export function linkError(err: unknown, prefix: "recovery_" | "invitation_"): boolean {
  return isApiError(err) && err.code.startsWith(prefix);
}
