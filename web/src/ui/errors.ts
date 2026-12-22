import type { TFunction } from "i18next";
import { useEffect } from "react";
import { ApiError, isApiError } from "../api/client";
import { coreErrorMessage } from "./coreErrors";

/** Human message for a failed request that is not tied to a field. Code of the first visit uses `ui/coreErrors`. */
export function errorMessage(t: TFunction, e: unknown): string {
  if (!isApiError(e)) return coreErrorMessage(t, e);
  switch (e.code) {
    case "agent_update_required": // KIN-231: the runner's agent does not implement the command
      return t("errors.agent_update_required");
    case "agent_update_running": // KIN-257: the Control Plane refuses a second agent update while one runs
      return t("errors.agent_update_running");
    case "member_starts_off": // KIN-384: a member's start where the Owner has not allowed it
      return t("errors.member_starts_off");
    case "not_your_task":
      return t("errors.not_your_task");
    case "hourly_message_limit": // KIN-518: an answer to the planner's options is a message of the plan discussion
    case "message_too_long":
      return t(`errors.${e.code}`);
    case "runners_unavailable": // KIN-551: an interrupt needs a runner connection from this process
    case "notes_unavailable":
      return t(`errors.${e.code}`);
    case "daily_start_limit":
      return t("errors.daily_start_limit");
    case "active_tasks": // KIN-248: the project's tracker changes only without active agent tasks
      return t("errors.active_tasks");
    case "local_tracker": // KIN-248: a YouTrack run by ID in a project on the built-in board
      return t("errors.local_tracker");
    case "not_local_tracker": // KIN-261: a change on the read-only board of a YouTrack project
      return t("errors.not_local_tracker");
    case "too_many_issues": // KIN-296: the project's board takes no more cards
      return t("errors.too_many_issues");
    case "step_up_required": // KIN-442: the shell prompts; this comes back with no way to confirm, or refused once more after it
      return Array.isArray(e.body?.methods) && e.body.methods.length === 0 ? t("stepUp.noMethod") : t("stepUp.tryAgain");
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
    case "passkey_only_needs_two": // KIN-443
      return t("errors.passkey_only_needs_two");
    case "recovery_choice_changed": // KIN-443
      return t("recover.recovery_choice_changed");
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
    default:
      return coreErrorMessage(t, e);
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
  "repository_role",
  "repository_description",
  "too_many_repositories",
  "base_url_https",
  "token_required_for_url",
  "token_is_password",
  "issue_format",
  "issue_project",
  "tag_format",
  "youtrack_login_format",
  "poll_interval_range",
  "webhook_secret_range",
  "pattern_format",
  "pattern_length",
  "pattern_comma",
  "pattern_braces",
  "pattern_negated",
  "pattern_drive",
  "pattern_stars",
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

/**
 * KIN-574: a read that fails in the background leaves what was read before on the screen. This half is in the app's screens' shared
 * chunk; the notice itself is app/StaleNotice.tsx.
 */
type Retry = () => unknown;

let sources: readonly Retry[] = [];
const listeners = new Set<() => void>();
const set = (next: readonly Retry[]) => {
  sources = next;
  listeners.forEach((l) => l());
};
export const subscribe = (l: () => void) => {
  listeners.add(l);
  return () => void listeners.delete(l);
};
export const staleSources = () => sources;

interface Read {
  isError: boolean;
  data: unknown;
  error: unknown;
  refetch: (options?: { cancelRefetch?: boolean }) => unknown;
}

/** The server said no (a lost session, no right, no such object), not that it could not answer now. */
const refused = (e: unknown) => e instanceof ApiError && e.status >= 400 && e.status < 500 && e.status !== 429;

/**
 * Whether the screen has nothing it may show for this read: it failed before it answered once, or the server refuses it
 * now. Otherwise a failure is the network's or the server's: what was read stays, and the app says it may be out of date
 * (`notice`: false where what was read is nobody's data).
 */
export function useLoadFailed(q: Read, notice = true): boolean {
  const failed = q.isError && (q.data === undefined || refused(q.error));
  const stale = notice && q.isError && !failed;
  const { refetch } = q;
  useEffect(() => {
    if (!stale) return;
    const retry = () => refetch({ cancelRefetch: false }); // two screens of one read ask once
    set([...sources, retry]);
    return () => set(sources.filter((x) => x !== retry));
  }, [stale, refetch]);
  return failed;
}
