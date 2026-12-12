import type { TFunction } from "i18next";
import { isApiError } from "../api/client";

/** Human message for a failed request that is not tied to a field. */
export function errorMessage(t: TFunction, e: unknown): string {
  if (!isApiError(e)) return t("errors.unknown");
  switch (e.code) {
    case "network":
      return t("errors.network");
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
    case "agent_update_required": // KIN-231: the runner's agent does not implement the command
      return t("errors.agent_update_required");
    case "agent_update_running": // KIN-257: the Control Plane refuses a second agent update while one runs
      return t("errors.agent_update_running");
    case "active_tasks": // KIN-248: the project's tracker changes only without active agent tasks
      return t("errors.active_tasks");
    case "local_tracker": // KIN-248: a YouTrack run by ID in a project on the built-in board
      return t("errors.local_tracker");
    case "not_local_tracker": // KIN-261: a change on the read-only board of a YouTrack project
      return t("errors.not_local_tracker");
    case "too_many_issues": // KIN-296: the project's board takes no more cards
      return t("errors.too_many_issues");
    case "maintenance":
      return t("errors.maintenance");
    case "validation": // a validation error not tied to a form field (e.g. from a row action)
      return validationMessage(t, e.detail) ?? t("errors.unknown");
    case "invitation_invalid":
      return t("invite.invitation_invalid");
    case "invitation_used":
      return t("invite.invitation_used");
    case "invitation_revoked":
      return t("invite.invitation_revoked");
    case "invitation_expired":
      return t("invite.invitation_expired");
    case "recovery_invalid":
      return t("recover.recovery_invalid");
    case "recovery_used":
      return t("recover.recovery_used");
    case "recovery_revoked":
      return t("recover.recovery_revoked");
    case "recovery_expired":
      return t("recover.recovery_expired");
    case "last_sign_in_method":
      return t("errors.last_sign_in_method");
    case "invitation_not_found":
      return t("errors.not_found");
    case "not_configured":
      return t("integrations.notConnected");
    case "not_bound":
      return t("intake.not_bound");
    case "invalid_transition":
      return t("runners.invalid_transition");
    case "stale_revision":
    case "already_decided":
    case "not_ready":
      return t(`approvals.err_${e.code}`);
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
      return t(`telegram.err_${e.code}`);
    default:
      return t("errors.unknown");
  }
}

const validationKeys = new Set([
  "login_format",
  "password_too_short",
  "password_too_long",
  "password_equals_login",
  "platform_name_format",
  "name_format",
  "slug_format",
  "role_unknown",
  "user_not_found",
  "owner_has_full_access",
  "user_disabled",
  "slug_taken",
  "password_reused",
  "owner_cannot_be_disabled",
  "owner_cannot_be_reset",
  "project_not_found",
  "ttl_out_of_range",
  "invitation_not_pending",
  "projects_required",
  "token_not_pending",
  "base_url_format",
  "base_url_scheme",
  "base_url_credentials",
  "token_format",
  "short_name_format",
  "owner_format",
  "repo_name_format",
  "branch_format",
  "branch_protected",
  "test_command_format",
  "base_url_https",
  "token_required_for_url",
  "issue_format",
  "issue_project",
  "tag_format",
  "youtrack_login_format",
  "poll_interval_range",
  "webhook_secret_range",
  "pattern_format",
  "too_many_patterns",
  "comment_required",
  "comment_format",
  "app_id_format",
  "private_key_format",
  "webhook_secret_short",
  "webhook_secret_format",
  "key_required_for_app",
  "youtrack_not_configured",
  "youtrack_unbound",
]);

/** Message for a server validation code, or undefined if unknown. */
export function validationMessage(t: TFunction, code: string | undefined): string | undefined {
  if (!code || !validationKeys.has(code)) return undefined;
  return t(`validation.${code}` as "validation.login_format");
}
