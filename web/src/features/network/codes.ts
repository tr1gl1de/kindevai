import type { TFunction } from "i18next";

const knownCodes = new Set([
  "required",
  "name_format",
  "proxy_scheme",
  "proxy_format",
  "proxy_host",
  "proxy_port",
  "proxy_username",
  "password_format",
  "strict_requires_proxy",
  "ip_format",
  "ip_family",
  "ip_not_public",
  "ip_range_too_wide",
  "ip_too_many",
  "diagnostic_url",
  "allow_rule",
  "allow_host",
  "allow_cidr",
  "allow_cidr_too_wide",
  "allow_cidr_forbidden",
  "allow_ports",
  "allow_too_many",
  "name_taken",
  "runner_inactive",
  "test_pending",
]);

/** Text of a validation code of the server. */
export function codeMessage(t: TFunction, code: string | undefined): string {
  return code && knownCodes.has(code) ? t(`network.v_${code}` as "network.v_required") : t("errors.unknown");
}

const reasonCodes = new Set([
  "proxy_unreachable",
  "proxy_auth_failed",
  "strict_requires_proxy",
  "diagnostic_failed",
  "diagnostic_invalid_response",
  "egress_ip_mismatch",
  "egress_ip_unverified",
  "endpoint_unreachable",
  "timeout",
  "dns_failed",
  "tls_failed",
  "unreachable",
  "bad_url",
  "busy",
  "failed",
]);

/** Why a test or one of its checks failed. */
export function reason(t: TFunction, code: string): string {
  return reasonCodes.has(code) ? t(`network.r_${code}` as "network.r_failed") : code;
}
