import { useTranslation } from "react-i18next";
import type { ProjectChatMessage } from "../../api/types";
import { Disclosure } from "../../ui/Disclosure";
import { Icon, type IconNode } from "../../ui/Icon";
import { errorIcon, infoIcon, successIcon } from "../../ui/icons";
import { TaskLink } from "./TaskLink";
import { clip, EXCERPT, own } from "./text";

const CODE_KEY = {
  task_merged: "projectChat.notice.task_merged",
  task_completed: "projectChat.notice.task_completed",
  task_failed: "projectChat.notice.task_failed",
  pr_opened: "projectChat.notice.pr_opened",
  run_failed: "projectChat.notice.run_failed",
  stopped: "projectChat.notice.stopped",
} as const;
type Code = keyof typeof CODE_KEY;
const ICON: Partial<Record<Code, IconNode>> = { task_merged: successIcon, task_completed: successIcon, task_failed: errorIcon, run_failed: errorIcon };
const WHY_KEY = {
  no_runner: "projectChat.notice.why_no_runner",
  timeout: "projectChat.notice.why_timeout",
  changed_files: "projectChat.notice.why_changed_files",
  agent_failed: "projectChat.notice.why_agent_failed",
} as const;

/** The headline of a platform message in the person's language: neutral words for a code this page does not know. */
export function useNoticeHeadline() {
  const { t } = useTranslation();
  return (m: ProjectChatMessage) => {
    const code = own(CODE_KEY, m.code);
    return code ? t(CODE_KEY[code]) : t("projectChat.notice.unknown");
  };
}

/**
 * A platform message (KIN-572) by its code: what happened, to which task, why, and the link to it. Title, summary and
 * detail are other people's or the agent's text. The task id is the platform's own value, so it may be a link.
 */
export function Notice({ message: m }: { message: ProjectChatMessage }) {
  const { t } = useTranslation();
  const headline = useNoticeHeadline();
  const code = own(CODE_KEY, m.code);
  const p = m.params ?? {};
  const u = p.untrusted ?? {};
  const why = own(WHY_KEY, p.reason);
  const failed = code === "task_failed";
  return (
    <div className={`chat-notice${code ? ` chat-notice-${code}` : ""}`}>
      <Icon of={(code && ICON[code]) || infoIcon} size={20} className="chat-notice-icon" />
      <div className="stack chat-notice-body">
        <p className="row chat-notice-head">
          <span>{headline(m)}</span>
          {!!p.pullRequest && <span className="muted small">PR #{p.pullRequest}</span>}
        </p>
        {u.title && <p className="project-chat-text">{clip(u.title, 200)}</p>}
        {!code && <p className="project-chat-text muted small">{m.text}</p>}
        {code === "run_failed" && (
          <p className="project-chat-text small">
            {why ? t(WHY_KEY[why]) : t("projectChat.notice.why_unknown")} {t(p.retrying ? "projectChat.notice.retrying" : "projectChat.notice.writeAgain")}
          </p>
        )}
        {u.detail && <Disclosure title={t("projectChat.notice.detail")} variant="technical"><p className="project-chat-text small">{clip(u.detail, 200)}</p></Disclosure>}
        {u.summary && failed && <p className="project-chat-text small">{clip(u.summary)}</p>}
        {u.summary && (!failed || u.summary.length > EXCERPT) && (
          <Disclosure title={t("projectChat.notice.summary")}><p className="project-chat-text small">{clip(u.summary, 2000)}</p></Disclosure>
        )}
        {p.taskId && <span><TaskLink id={p.taskId} title={u.title} /></span>}
      </div>
    </div>
  );
}
