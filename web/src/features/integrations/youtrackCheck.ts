import type { TFunction } from "i18next";
import type { ConnectionCheck } from "../../api/types";

const KNOWN = ["unauthorized", "not_found", "unreachable", "redirected", "unexpected_status", "bad_response", "bad_url", "timeout", "not_configured"];

/** Why YouTrack could not be read, with the server's short detail. */
export function youtrackCheckFailure(t: TFunction, check: ConnectionCheck): string {
  const code = check.code && KNOWN.includes(check.code) ? check.code : "unknown";
  const text = t(`integrations.check_${code}` as "integrations.check_unknown");
  return check.detail ? `${text} (${check.detail})` : text;
}
