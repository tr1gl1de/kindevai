import type { TFunction } from "i18next";
import { isApiError } from "../api/client";
import { isOffline } from "../api/connection";

/**
 * Human message for a failed request of the first visit: sign-in, the shell, the Overview. Its strings are in the core
 * catalogue (i18n/core.ts). Pages import `errorMessage` from `ui/errors`, which knows every code (KIN-270).
 */
export function coreErrorMessage(t: TFunction, e: unknown): string {
  if (!isApiError(e)) return t("errors.unknown");
  switch (e.code) {
    case "step_up_cancelled": // KIN-442: not an error; the step-up prompt has said that nothing was changed
      return "";
    case "network":
      return t(isOffline() ? "errors.offline" : "errors.network");
    case "rate_limited":
      return t("errors.rate_limited");
    case "forbidden":
      return t("errors.forbidden");
    case "internal":
      return t("errors.internal");
    case "unauthenticated":
      return t("errors.unauthenticated");
    case "cross_origin":
      return t("errors.cross_origin");
    case "not_found":
      return t("errors.not_found");
    case "maintenance":
      return t("errors.maintenance");
    case "telegram_not_configured":
    case "telegram_auth_invalid":
    case "telegram_auth_expired":
    case "telegram_not_linked":
    case "account_disabled":
    case "telegram_taken":
    case "telegram_already_linked":
    case "link_invalid":
    case "link_expired":
    case "link_used":
    case "link_cancelled":
    case "link_claimed":
    case "link_not_confirmed":
    case "connection_check_unavailable": // the Owner's "Check connection" on a server that cannot queue one
      return t(`telegram.err_${e.code}`);
    default:
      return t("errors.unknown");
  }
}
