import { useTranslation } from "react-i18next";
import type { ProjectChatMessage } from "../../api/types";
import { Disclosure } from "../../ui/Disclosure";
import { Icon, type IconNode } from "../../ui/Icon";
import { errorIcon, infoIcon, queuesIcon, successIcon } from "../../ui/icons";
import type { ChatScope } from "./api";
import { CommandReply, commandReply, useCommandHeadline } from "./Commands";
import { MachinesWay } from "./RunLine";
import { TaskLink } from "./TaskLink";
import { clip, EXCERPT, own } from "./text";

const CODE_KEY = {
  task_merged: "projectChat.notice.task_merged",
  task_completed: "projectChat.notice.task_completed",
  task_failed: "projectChat.notice.task_failed",
  pr_opened: "projectChat.notice.pr_opened",
  run_failed: "projectChat.notice.run_failed",
  stopped: "projectChat.notice.stopped",
  withheld: "projectChat.notice.withheld",
} as const;
type Code = keyof typeof CODE_KEY;
const ICON: Partial<Record<Code, IconNode>> = { task_merged: successIcon, task_completed: successIcon, task_failed: errorIcon, run_failed: errorIcon };
const WHY_KEY = {
  no_runner: "projectChat.notice.why_no_runner",
  timeout: "projectChat.notice.why_timeout",
  changed_files: "projectChat.notice.why_changed_files",
  agent_failed: "projectChat.notice.why_agent_failed",
  no_agent: "projectChat.notice.why_no_agent",
} as const;

const WAIT_HEAD = { no_runner: "projectChat.notice.waits_machine", no_agent: "projectChat.notice.waits_agent" } as const;
const WAIT_TODO = { no_runner: "projectChat.notice.waits_machine_todo", no_agent: "projectChat.notice.waits_agent_todo" } as const;
/** KIN-657/653: a run that only waits for a machine (or its AI program) is no failure: it is answered by itself later. */
function waitsFor(m: ProjectChatMessage): keyof typeof WAIT_HEAD | undefined {
  return m.code === "run_failed" && m.params?.retrying ? own(WAIT_HEAD, m.params.reason) : undefined;
}

/** The headline of a platform message in the person's language: neutral words for a code this page does not know. */
export function useNoticeHeadline() {
  const { t } = useTranslation();
  const command = useCommandHeadline();
  return (m: ProjectChatMessage) => {
    const answered = command(m);
    if (answered) return answered;
    const wait = waitsFor(m);
    if (wait) return t(WAIT_HEAD[wait]);
    const code = own(CODE_KEY, m.code);
    return code ? t(CODE_KEY[code]) : t("projectChat.notice.unknown");
  };
}

/**
 * A platform message (KIN-572) by its code: what happened, to which task, why, and the link to it. Title, summary and
 * detail are other people's or the agent's text. The task id is the platform's own value, so it may be a link.
 * A reply to a command of the chat (Commands.tsx) is drawn by its own component; it needs the chat it stands in.
 */
export function Notice({ message: m, projectId, projects }: { message: ProjectChatMessage; projectId: ChatScope; projects?: Map<string, string> }) {
  const { t } = useTranslation();
  const headline = useNoticeHeadline();
  if (commandReply(m)) return <CommandReply message={m} projectId={projectId} projects={projects} />;
  const wait = waitsFor(m);
  const code = wait ? undefined : own(CODE_KEY, m.code);
  const p = m.params ?? {};
  if (wait) {
    return (
      <div className="chat-notice">
        <Icon of={queuesIcon} size={20} className="chat-notice-icon" />
        <div className="stack chat-notice-body">
          <p className="row chat-notice-head">{t(WAIT_HEAD[wait])}</p>
          <p className="chat-plain-text small">{t(WAIT_TODO[wait])}</p>
          <p className="small run-todo"><MachinesWay /></p>
        </div>
      </div>
    );
  }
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
        {(p.taskId || u.title) && <p className="chat-plain-text">{p.taskId ? <TaskLink id={p.taskId} title={u.title} /> : clip(u.title!, 200)}</p>}
        {!code && <p className="chat-plain-text muted small">{m.text}</p>}
        {code === "run_failed" && (
          <p className="chat-plain-text small">
            {why ? t(WHY_KEY[why]) : t("projectChat.notice.why_unknown")} {t(p.retrying ? "projectChat.notice.retrying" : "projectChat.notice.writeAgain")}
          </p>
        )}
        {u.detail && <Disclosure title={t("projectChat.notice.detail")} variant="technical"><p className="chat-plain-text small">{clip(u.detail, 200)}</p></Disclosure>}
        {u.summary && failed && <p className="chat-plain-text small">{clip(u.summary)}</p>}
        {u.summary && (!failed || u.summary.length > EXCERPT) && (
          <Disclosure title={t("projectChat.notice.summary")}><p className="chat-plain-text small">{clip(u.summary, 2000)}</p></Disclosure>
        )}
      </div>
    </div>
  );
}
