import type { TFunction } from "i18next";
import { isApiError } from "../../api/client";
import { errorMessage } from "../../ui/errors";

/** What a refused or lost decision means and what to do next (KIN-583). The server's own sentence is not shown. */
export function reviewFailure(t: TFunction, error: unknown): string {
  // KIN-528: the typed reason of a merge GitHub refused is worded here, once the server sends one.
  switch (isApiError(error) ? error.code : "") {
    case "stale_revision": return t("reviewCard.err_stale_revision");
    case "already_decided": return t("reviewCard.err_already_decided");
    case "not_ready": return t("reviewCard.err_not_ready");
    case "rework_exhausted": return t("reviewCard.err_rework_exhausted");
    case "forbidden": return t("reviewCard.err_forbidden");
    case "step_up_required": return errorMessage(t, error);
    default: return t("reviewCard.err_other", { error: errorMessage(t, error) });
  }
}
