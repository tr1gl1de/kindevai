import type { TFunction } from "i18next";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useMemo, useRef, useState, type ReactNode, type RefObject } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Approval, DiscussionAttachment, DiscussionMessage, DiscussionThread } from "../../api/types";
import { Disclosure } from "../../ui/Disclosure";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Composer } from "../../ui/Composer";
import { MessageActions } from "../../ui/MessageActions";
import { MessageList, type ChatMessage } from "../../ui/MessageList";
import { ToolCallList } from "../../ui/ToolCalls";
import { Spinner } from "../../ui/Spinner";
import { TechnicalDetails } from "../../ui/TechnicalDetails";
import { ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { RelativeTime } from "../../ui/RelativeTime";
import { useMe } from "../identity/api";
import { DraftNotice } from "../request/DraftNotice";
import { noNews } from "../request/unsent";
import { useDraft, type ChatDraft } from "../request/useDraft";
import { useUnsent } from "../request/useUnsent";
import { AttemptThinking } from "../thinking/ThinkingBlock";
import { AttemptToolCalls } from "../thinking/AttemptTools";
import { revisionPath } from "../tasks/api";
import { isOpen, limitHit, readThread, threadKey, useDiscussion, useCancelMessage, usePostMessage, useRetryMessage, type LimitHit } from "./api";
import { MessageArtifacts } from "../artifacts/ArtifactsPanel";
import { DraftFiles, filesHint, MessageAttachments, useDraftAttachments } from "./Attachments";
import { plainText } from "./plainText";
import { Markdown } from "../../ui/Markdown";
import "./planDiscussion.css";
import { agentLabel } from "../../ui/labels";
import { sdkFix, sdkLabel } from "../sdkInstall/sdk";

export interface DiscussionPanelProps {
  taskId: string;
  /** The task's current plan revision. */
  currentRevision: number;
  /** The viewer may manage the task (Owner / project admin); undefined when the page does not know. */
  canManage?: boolean;
  /** The task's approvals, to link a new revision to its approval (which shows the diff); omitted when not visible. */
  approvals?: Approval[];
  /** h3 inside a page section (task page), h2 as a page section of its own (approval page). */
  level?: 2 | 3;
  /** KIN-399, the hybrid shell: words only, every piece of code left out (plainText). */
  plain?: boolean;
  /** KIN-684: beside the task's one chat this is a reply on the plan: its field opens on demand. */
  onDemand?: boolean;
}

/**
 * The plan discussion with the AI (KIN-44 over the KIN-43 API): the thread, the state of each message, revisions the
 * answers created and a composer for the Owner and project admins. KIN-430: built from the shared chat parts (KIN-429)
 * as the task chat is — the list scrolls inside a column of bounded height, the composer at its bottom (Enter sends),
 * the AI's thinking folded over the answer being written, Copy on every message and Edit on the last question.
 * Message texts are untrusted: the person's are text, the AI's Markdown through ui/Markdown.
 */
export function DiscussionPanel({ taskId, currentRevision, canManage, approvals, level = 3, plain, onDemand }: DiscussionPanelProps) {
  const { t } = useTranslation();
  const q = useDiscussion(taskId);
  const titleId = useId();
  const H = level === 2 ? "h2" : "h3";
  useRefreshOnNews(taskId, q.data);

  return (
    <section aria-labelledby={titleId} className={level === 2 ? "discussion page-section" : "discussion"}>
      <H id={titleId} tabIndex={-1}>
        {t("planDiscussion.title")}
      </H>
      {q.data ? (
        <>
          {/* A failed background poll keeps the thread and the draft; polling goes on and recovers by itself. */}
          {q.isError && <p className="card warn">{t("planDiscussion.refreshFailed")}</p>}
          <Thread level={level} taskId={taskId} th={q.data} currentRevision={currentRevision} canManage={canManage} approvals={approvals} plain={plain} onDemand={onDemand} />
        </>
      ) : q.isError ? (
        <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : (
        <Loading label={t("planDiscussion.loading")} />
      )}
    </section>
  );
}

/** A new answer or notice may have changed the plan: refresh the task and its approvals. */
export function useRefreshOnNews(taskId: string, th: DiscussionThread | undefined) {
  const qc = useQueryClient();
  // Only an answer, a notice or a message that ended can change the plan; PENDING → DELIVERED cannot.
  const settled = th?.messages.filter((m) => m.role !== "user" || m.status === "ANSWERED" || m.status === "FAILED" || m.status === "CANCELLED") ?? [];
  const last = settled.at(-1);
  const mark = last ? `${last.id}|${last.status}|${settled.length}` : "";
  const seen = useRef<string>(undefined);
  useEffect(() => {
    if (!mark) return;
    if (seen.current !== undefined && seen.current !== mark) {
      void qc.invalidateQueries({ queryKey: ["tasks", "one", taskId] });
      void qc.invalidateQueries({ queryKey: ["approvals", "task", taskId] });
      void qc.invalidateQueries({ queryKey: ["approvals", "one"] });
    }
    seen.current = mark;
  }, [mark, qc, taskId]);
}

function Thread({ level, taskId, th, currentRevision, canManage, approvals, plain, onDemand = false }: {
  level: 2 | 3;
  taskId: string;
  th: DiscussionThread;
  currentRevision: number;
  canManage?: boolean;
  approvals?: Approval[];
  plain?: boolean;
  onDemand?: boolean;
}) {
  const { t } = useTranslation();
  const me = useMe(true);
  const draft = usePlanDraft(taskId);
  const box = useRef<HTMLTextAreaElement>(null);
  const retryable = retryableId(th);
  const lastQuestion = [...th.messages].reverse().find((m) => m.role === "user");
  // A question may be put back to edit while nothing waits for the AI (the server takes one at a time).
  const editable = th.canWrite && !th.inFlight && !th.messages.some(isOpen) ? lastQuestion : undefined;
  // The question back in the composer, to change and send anew; the field takes the focus once it shows the text.
  const [edits, setEdits] = useState(0);
  useEffect(() => {
    if (edits) box.current?.focus();
  }, [edits]);
  const edit = (text: string) => {
    draft.setText(text);
    setEdits((n) => n + 1);
  };
  const shown = th.messages.map((m) => chatMessage(t, m, {
    level, taskId, currentRevision, approvals, plain,
    mine: m.author === me.data?.id,
    retryable: m.id === retryable,
    canDeleteFiles: th.canDeleteAttachments,
    onEdit: m === editable ? () => edit(m.text) : undefined,
  }));
  // The answer being written: what the AI thinks, folded over it (KIN-371).
  const answering = th.messages.find((m) => m.role === "user" && m.status === "DELIVERED");
  if (answering) {
    shown.push({
      id: `answering-${answering.id}`,
      author: "agent",
      authorName: t("planDiscussion.authorAI"),
      text: "",
      streaming: true,
      activity: th.running && (
        <>
          <AttemptThinking taskId={taskId} stepId={th.running.stepId} fence={th.running.fence} agent={th.running.agent} live />
          <AttemptToolCalls taskId={taskId} stepId={th.running.stepId} fence={th.running.fence} live />
        </>
      ),
    });
  }
  const unsent = usePlanUnsent(taskId, draft, box);
  if (unsent.line) shown.push(unsent.line);
  // What is begun, waits or can be stopped is never behind the button; once open the field stays.
  const [replying, setReplying] = useState(!onDemand);
  if (!replying && (draft.text || th.drafts?.length || th.inFlight || unsent.waiting)) setReplying(true);
  return (
    <div className="chat-column discussion-chat">
      {shown.length === 0 ? (
        // KIN-188: a chat nobody can write in says only why (in the footer).
        th.canWrite && <p className="discussion-empty">{t("planDiscussion.empty")}</p>
      ) : (
        <MessageList label={t("planDiscussion.messages")} messages={shown} />
      )}
      {replying || !th.canWrite ? (
        <ThreadFooter taskId={taskId} th={th} canManage={canManage} draft={draft} unsent={unsent} box={box} />
      ) : (
        <div className="row">
          <Button onClick={() => {
            setReplying(true);
            setEdits((n) => n + 1); // the field takes the focus
          }}>{t("planDiscussion.reply")}</Button>
          <span className="muted small">{t("planDiscussion.reapprovalNote")}</span>
        </div>
      )}
    </div>
  );
}

/** What a message of the thread is in the shared chat list. */
function chatMessage(t: TFunction, m: DiscussionMessage, o: {
  level: 2 | 3;
  taskId: string;
  currentRevision: number;
  approvals?: Approval[];
  plain?: boolean;
  mine: boolean;
  retryable: boolean;
  canDeleteFiles?: boolean;
  onEdit?: () => void;
}): ChatMessage {
  if (m.role === "system") {
    let body: ReactNode;
    if (m.notice === "revision_created" && m.revision) {
      body = <RevisionCard level={o.level} taskId={o.taskId} revision={m.revision} currentRevision={o.currentRevision} approvals={o.approvals} at={m.createdAt} />;
    } else if (m.notice === "conflict_resolved" || m.notice === "conflict_stopped") {
      body = <ConflictNotice m={m} />;
    } else {
      body = <p className="card warn">{noticeText(t, m)}</p>;
    }
    return { id: m.id, author: "notice", text: noticeText(t, m), body };
  }
  const files = (m.attachments?.length ?? 0) + (m.artifacts?.length ?? 0) > 0 ? (
    <>
      {m.attachments && m.attachments.length > 0 && <MessageAttachments taskId={o.taskId} files={m.attachments} canDelete={o.canDeleteFiles} />}
      {m.artifacts && m.artifacts.length > 0 && <MessageArtifacts taskId={o.taskId} files={m.artifacts} />}
    </>
  ) : undefined;
  const words = o.plain ? plainText(m.text, t("planDiscussion.codeLeftOut")) : m.text;
  if (m.role === "assistant") {
    const author = [t("planDiscussion.authorAI"), m.agent && agentLabel(t, m.agent), m.model].filter(Boolean).join(" · ");
    return {
      id: m.id,
      author: "agent",
      authorName: author,
      text: m.text,
      by: { id: [m.author, m.model].join("/"), name: author, at: m.createdAt, about: <MessageAbout m={m} />, aboutKey: `${m.planRevision}/agent` },
      activity: m.tools && <ToolCallList tools={m.tools} />,
      body: o.plain ? <p className="discussion-text">{words}</p> : <Markdown text={m.text} fold={{ json: t("planDiscussion.planJson") }} />,
      under: files,
      actions: m.text ? <MessageActions text={m.text} /> : undefined,
    };
  }
  const author = o.mine ? t("planDiscussion.authorYou") : t("planDiscussion.authorOther");
  return {
    id: m.id,
    author: "user",
    authorName: author,
    text: m.text,
    by: { id: m.author, name: author, at: m.createdAt, about: <MessageAbout m={m} />, // A failure never goes on a turn: its words stand over it, whatever stands above.
      aboutKey: m.status === "FAILED" ? m.id : `${m.planRevision}/${m.status}` },
    body: o.plain ? words : undefined,
    under: files,
    error: m.status === "CANCELLED" ? <p className="muted small">{t("planDiscussion.cancelled")}</p> : m.status === "FAILED" && (m.reason || o.retryable) ? (
      <>
        <p>{t("taskChat.failed")}</p>
        {m.reason && <TechnicalDetails>{m.reason}</TechnicalDetails>}
        {o.retryable && <RetryButton taskId={o.taskId} id={m.id} />}
      </>
    ) : undefined,
    actions: m.text ? <MessageActions text={m.text} onEdit={o.onEdit} /> : undefined,
  };
}

/** Over a message, after who wrote it and when: the revision it is about, and a question's state — plain words. */
function MessageAbout({ m }: { m: DiscussionMessage }) {
  const { t } = useTranslation();
  return (
    <>
      <span>{t("planDiscussion.aboutRevision", { n: m.planRevision })}</span>
      {m.role === "user" && (
        <>
          {" · "}
          <MessageState m={m} />
        </>
      )}
    </>
  );
}

/** Where a question stands. A failure has the one badge; a question on its way shows a spinner and reads in the text's colour. */
function MessageState({ m }: { m: DiscussionMessage }) {
  const { t } = useTranslation();
  const words = t(`planDiscussion.status.${m.status}`);
  return (
    <span className={`discussion-status status-${m.status}`}>
      {isOpen(m) && <Spinner size="sm" />}
      {m.status === "FAILED" ? <Badge tone="danger">{words}</Badge> : words}
    </span>
  );
}

/**
 * What follows the messages: how many were used, whether the AI is answering, and the composer — or why the viewer
 * cannot write (read-only, closed).
 */
function ThreadFooter({ taskId, th, canManage, draft, unsent, box }: {
  taskId: string;
  th: DiscussionThread;
  canManage?: boolean;
  /** The text being written (usePlanDraft): the screen's, so that it can put a question back to edit. */
  draft: ChatDraft;
  /** What waits for the network (usePlanUnsent): the screen's, as its line stands in the screen's list. */
  unsent: ReturnType<typeof usePlanUnsent>;
  box?: RefObject<HTMLTextAreaElement | null>;
}) {
  const { t } = useTranslation();
  return (
    <>
      {th.canWrite && th.limits.maxMessagesPerPlan - th.used <= FEW && (
        <p className="muted small">{t("planDiscussion.used", { used: th.used, max: th.limits.maxMessagesPerPlan })}</p>
      )}
      {th.inFlight && (
        <p className="line" aria-live="polite">
          <Spinner size="sm" /> {t("planDiscussion.inFlight")}
        </p>
      )}
      {th.canWrite ? (
        <PlanComposer taskId={taskId} th={th} draft={draft} unsent={unsent} box={box} canManage={canManage} />
      ) : (
        <p className="muted discussion-readonly">
          {canManage === false ? t("planDiscussion.readOnly") : canManage ? t("planDiscussion.closed") : t("planDiscussion.cannotWrite")}
        </p>
      )}
    </>
  );
}

/** The id of the user's last message when it failed and the viewer may send it again. */
export function retryableId(th: DiscussionThread): string | undefined {
  const last = [...th.messages].reverse().find((m) => m.role === "user");
  return th.canWrite && last?.status === "FAILED" ? last.id : undefined;
}

export function MessageItem({ level, m, mine, taskId, retryable, currentRevision, approvals, timeOnly, canDeleteFiles, plain }: {
  level: 2 | 3;
  m: DiscussionMessage;
  mine: boolean;
  taskId: string;
  retryable: boolean;
  currentRevision: number;
  approvals?: Approval[];
  /** Under a day header (the task timeline): the clock time only (KIN-186). */
  timeOnly?: boolean;
  /** The reader may delete the message's sent files (KIN-229). */
  canDeleteFiles?: boolean;
  /** KIN-399: words only (the hybrid shell). */
  plain?: boolean;
}) {
  const { t } = useTranslation();
  if (m.role === "system") {
    if (m.notice === "revision_created" && m.revision) {
      return (
        <li data-kind="message" className="discussion-msg discussion-system">
          <RevisionCard level={level} taskId={taskId} revision={m.revision} currentRevision={currentRevision} approvals={approvals}
            at={m.createdAt} timeOnly={timeOnly} />
        </li>
      );
    }
    if (m.notice === "conflict_resolved" || m.notice === "conflict_stopped") {
      return (
        <li data-kind="message" className="discussion-msg discussion-system">
          <ConflictNotice m={m} />
        </li>
      );
    }
    return (
      <li data-kind="message" className="discussion-msg discussion-system">
        <p className="card warn">{noticeText(t, m)}</p>
      </li>
    );
  }
  const author =
    m.role === "assistant"
      ? [t("planDiscussion.authorAI"), m.agent && agentLabel(t, m.agent), m.model].filter(Boolean).join(" · ")
      : mine
        ? t("planDiscussion.authorYou")
        : t("planDiscussion.authorOther");
  return (
    <li data-kind="message" className={`discussion-msg discussion-${m.role}`}>
      <div className="discussion-meta">
        <strong>{author}</strong>
        <RelativeTime iso={m.createdAt} className="muted" timeOnly={timeOnly} />
        <span className="muted small">{t("planDiscussion.aboutRevision", { n: m.planRevision })}</span>
        {m.role === "user" && <MessageState m={m} />}
      </div>
      {plain ? (
        m.text && <p className="discussion-text">{plainText(m.text, t("planDiscussion.codeLeftOut"))}</p>
      ) : m.role === "assistant" ? (
        <>
          <ToolCallList tools={m.tools} />
          <Markdown text={m.text} fold={{ json: t("planDiscussion.planJson") }} />
        </>
      ) : (
        m.text && <p className="discussion-text">{m.text}</p>
      )}
      {m.attachments && m.attachments.length > 0 && <MessageAttachments taskId={taskId} files={m.attachments} canDelete={canDeleteFiles} />}
      {m.artifacts && m.artifacts.length > 0 && <MessageArtifacts taskId={taskId} files={m.artifacts} />}
      {m.status === "FAILED" && m.reason && (
        <>
          <p className="small">{t("taskChat.failed")}</p>
          <TechnicalDetails>{m.reason}</TechnicalDetails>
        </>
      )}
      {retryable && <RetryButton taskId={taskId} id={m.id} />}
    </li>
  );
}

/**
 * What the agent did about a merge conflict (KIN-389), in plain words in the reader's language: what clashed, how it was
 * resolved, what was tested; or why it stopped and what the person can do. File names only as a folded list, never code.
 */
export function ConflictNotice({ m }: { m: DiscussionMessage }) {
  const { t } = useTranslation();
  const d = m.details ?? {};
  const files = (d.files ?? "").split(", ").filter(Boolean);
  const base = d.base ?? "dev";
  const pr = d.pullRequest ?? "";
  const branch = d.branch ?? "";
  const resolved = m.notice === "conflict_resolved";
  return (
    <div className={resolved ? "stack" : "card warn"}>
      {resolved ? (
        <>
          <p>{t("planDiscussion.notices.conflict_resolved", { base, count: Number(d.count) || files.length, pr })}</p>
          {d.summary && <p>{t("planDiscussion.notices.conflict_agentSaid", { summary: d.summary })}</p>}
          <p>
            {t(`planDiscussion.notices.conflict_tests_${d.tests || "not_configured"}`, {
              defaultValue: t("planDiscussion.notices.conflict_tests_not_configured"),
            })}{" "}
            {t(d.reviewed === "true" ? "planDiscussion.notices.conflict_reviewed" : "planDiscussion.notices.conflict_notReviewed")}
          </p>
        </>
      ) : (
        <>
          <p>
            {t("planDiscussion.notices.conflict_stopped", { base, pr })}{" "}
            {t(`planDiscussion.notices.conflict_stop_${d.code}`, { defaultValue: t("planDiscussion.notices.conflict_stop_failed") })}
          </p>
          <p>{t("planDiscussion.notices.conflict_options", { base, branch })}</p>
        </>
      )}
      {files.length > 0 && (
        <Disclosure title={t("planDiscussion.notices.conflict_files", { count: files.length })}>
          <ul>
            {files.map((f) => (
              <li key={f}>{f}</li>
            ))}
          </ul>
        </Disclosure>
      )}
    </div>
  );
}

const optionsPrefix = "the offered options were not accepted: ";
const rejectedPrefix = "the proposed plan was not accepted: ";

export function noticeText(t: TFunction, m: DiscussionMessage): string {
  switch (m.notice) {
    case "plan_rejected":
      return t("planDiscussion.notices.plan_rejected", {
        reason: m.text.startsWith(rejectedPrefix) ? m.text.slice(rejectedPrefix.length) : m.text,
      });
    case "options_rejected":
      return t("planDiscussion.notices.options_rejected", {
        reason: m.text.startsWith(optionsPrefix) ? m.text.slice(optionsPrefix.length) : m.text,
      });
    case "plan_outdated":
    case "plan_not_applied":
    case "tracker_tools_off":
      return t(`planDiscussion.notices.${m.notice}`);
    case "merged_on_github": // KIN-611: details are plain text (a GitHub login, branch names)
    case "merged_unchecked":
    case "merged_elsewhere":
      return t(`planDiscussion.notices.${m.notice}`, {
        pr: m.details?.pullRequest ?? "", repository: m.details?.repository ?? "", base: m.details?.base || "dev",
        into: m.details?.into ?? "", checked: m.details?.checked?.slice(0, 10) ?? "",
        merged: m.details?.merged?.slice(0, 10) ?? "", by: m.details?.by || t("planDiscussion.notices.merged_bySomebody"),
      });
    case "sdk_installed": // details are of the platform's closed lists; a runner's id and a step's key are plain text
      return t("planDiscussion.notices.sdk_installed", {
        runner: m.details?.runner ?? "", step: m.details?.step ?? "", sdk: sdkLabel(t, m.details?.sdk ?? "", m.details?.version ?? ""),
        source: m.details?.source ?? "", sha256: m.details?.sha256 ?? "",
      });
    case "sdk_install_failed":
      return t("planDiscussion.notices.sdk_install_failed", {
        runner: m.details?.runner ?? "", step: m.details?.step ?? "", sdk: sdkLabel(t, m.details?.sdk ?? "", m.details?.version ?? ""),
        fix: sdkFix(t, m.details?.code ?? ""),
      });
    default:
      return m.text;
  }
}

/** The revision an answer created: what it means for the approval, and a link to its diff page (KIN-97). */
function RevisionCard({ level, taskId, revision, currentRevision, approvals, at, timeOnly }: {
  level: 2 | 3;
  taskId: string;
  revision: number;
  currentRevision: number;
  approvals?: Approval[];
  /** When the revision was created (ISO). */
  at: string;
  timeOnly?: boolean;
}) {
  const { t } = useTranslation();
  const titleId = useId();
  const approval = approvals?.find((a) => a.scope === "execute" && a.planRevision === revision);
  const replaced = revision < currentRevision;
  const H = level === 2 ? "h3" : "h4";
  return (
    <article aria-labelledby={titleId} className={replaced ? "discussion-revision" : "card discussion-revision discussion-revision-current"}>
      <H id={titleId}>{t("planDiscussion.revisionTitle", { n: revision })}</H>
      <p>{t("planDiscussion.revisionCreated", { n: revision })}</p>
      {replaced ? (
        <p className="muted">{t("planDiscussion.revisionReplaced", { n: currentRevision })}</p>
      ) : approval?.state === "pending" ? (
        <p>
          <strong>{t("planDiscussion.reapprove", { n: revision })}</strong>
        </p>
      ) : null}
      <p className="discussion-meta">
        <Link className="tap-link" to={revisionPath(taskId, revision)}>
          {revision > 1 ? t("planDiscussion.diffLink", { n: revision - 1 }) : t("planDiscussion.planLink", { n: revision })}
        </Link>
        <RelativeTime iso={at} className="muted" timeOnly={timeOnly} />
      </p>
    </article>
  );
}

export function RetryButton({ taskId, id }: { taskId: string; id: string }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const retry = useRetryMessage(taskId);
  const [error, setError] = useState<LimitHit | string>();
  return (
    <div>
      <Button disabled={retry.isPending}
        onClick={() => {
          setError(undefined);
          retry.mutate(id, {
            onSuccess: () => notify(t("planDiscussion.retried")),
            onError: (e) => setError(limitHit(e) ?? errorMessage(t, e)),
          });
        }}>
        {retry.isPending ? t("planDiscussion.retrying") : t("planDiscussion.retry")}
      </Button>
      {typeof error === "object" ? <LimitAlert hit={error} /> : <FormAlert message={error} />}
    </div>
  );
}

function LimitAlert({ hit }: { hit: LimitHit }) {
  const { t, i18n } = useTranslation();
  const minutes = Math.max(1, Math.ceil(hit.retryAfterSec / 60));
  return (
    <p role="alert" className="form-alert">
      {t(`planDiscussion.limits.${hit.code}`, { limit: hit.limit, minutes })}
      {hit.at && <> {t("planDiscussion.retryAt", { at: formatDateTime(hit.at, i18n.language) })}</>}
    </p>
  );
}

const chars = (s: string) => [...s].length;
/** As the task's chat (FeedComposer): the messages used are told when this few are left, the length from this share on. */
const FEW = 5;
const NEAR = 0.8;

/** The words for the plan chat of a task not sent yet (KIN-580), by person. */
function usePlanDraft(taskId: string): ChatDraft {
  const me = useMe(true).data?.id;
  return useDraft(taskPlace(me, taskId), "plan");
}

/** One field for a task wherever it is written in (KIN-435): the words begun here go on in the task's feed. */
export const taskPlace = (me: string | undefined, taskId: string) => (me ? `${me}/chat/task/${taskId}` : "");

/** The plan chat's message that waits for the network (KIN-581); its files wait with it, out of the field. */
function usePlanUnsent(taskId: string, draft: ChatDraft, box: RefObject<HTMLTextAreaElement | null>) {
  const me = useMe(true).data?.id;
  const [returned, setReturned] = useState<{ files: DiscussionAttachment[] }>();
  const unsent = useUnsent(taskPlace(me, taskId), draft, box, useLimitWords(), (m) => m.files && setReturned({ files: m.files }));
  /** `returned`: the files of a message that was taken back. */
  return { ...unsent, returned };
}

/** A refusal in one sentence: the limit it hit, else the error. */
function useLimitWords() {
  const { t } = useTranslation();
  return (e: unknown) => {
    const hit = limitHit(e);
    return hit ? t(`planDiscussion.limits.${hit.code}`, { limit: hit.limit, minutes: Math.max(1, Math.ceil(hit.retryAfterSec / 60)) }) : errorMessage(t, e);
  };
}

/**
 * The plan chat's composer: ui/Composer (Enter sends, Shift+Enter starts a line) with the files of the message, the
 * characters counted against the limit, and why a message could not go — the limit it hit, with when to continue.
 */
function PlanComposer({ taskId, th, draft, unsent, box, canManage }: { taskId: string; th: DiscussionThread; draft: ChatDraft;
  unsent: ReturnType<typeof usePlanUnsent>; box?: RefObject<HTMLTextAreaElement | null>; canManage?: boolean }) {
  const { t, i18n } = useTranslation();
  const me = useMe(true);
  const cancel = useCancelMessage(taskId);
  // Stop (KIN-459): while a question waits or is answered, for its author and the project's managers.
  const waiting = th.messages.find(isOpen);
  const mayStop = !!waiting && (waiting.author === me.data?.id || !!canManage);
  const notify = useNotify();
  const post = usePostMessage();
  const own = useRef<HTMLTextAreaElement>(null);
  const ref = box ?? own;
  const qc = useQueryClient();
  const { text, setText } = draft;
  const [error, setError] = useState<LimitHit | string>();
  const max = th.limits.maxMessageChars;
  const count = chars(text);
  const away = unsent.waiting?.files;
  const drafts = useMemo(() => th.drafts?.filter((a) => !away?.some((f) => f.id === a.id)), [th.drafts, away]);
  const att = useDraftAttachments(taskId, th.attachmentLimits, drafts);
  const { back } = att;
  const { returned } = unsent;
  useEffect(() => {
    if (returned) back(returned.files);
  }, [returned, back]);

  const send = (value: string) => {
    if (unsent.sending) return;
    setError(undefined);
    if (att.busy || att.failed) {
      setError(t(att.busy ? "planDiscussion.attachments.stillUploading" : "planDiscussion.attachments.removeFailedFirst"));
      return;
    }
    const wrong = !value && att.ids.length === 0 ? t("planDiscussion.required")
      : chars(value) > max ? t("planDiscussion.limits.message_too_long", { limit: max }) : undefined;
    if (wrong) {
      setError(wrong);
      ref.current?.focus();
      return;
    }
    const ids = att.ids;
    const files = att.items.flatMap((i) => i.attachment ?? []);
    // One request key per draft (KIN-397, as the task chat), kept with it: the same while the same text and files are
    // tried again, so the server gives the first message back instead of storing a second. The promise, not the
    // callbacks of mutate(): those are dropped when the chat is taken down while the message is on its way.
    unsent.send(value, {
      post: (requestKey, signal) => post.mutateAsync({ taskId, text: value, attachments: ids, requestKey, signal }),
      // Written about the plan and the answers on screen: not for others that came meanwhile.
      mark: () => {
        const seen = new Set((qc.getQueryData<DiscussionThread>(threadKey(taskId)) ?? th).messages.map((m) => m.id));
        return async (tried, requestKey) => noNews(seen, (await readThread(taskId)).messages, requestKey, tried);
      },
    }, { files, as: "plan" }).then(
      (done) => {
        if (done === undefined) return;
        att.sent(ids); // gone, or waiting with their message
        if (done) notify(t("planDiscussion.sent"));
      },
      (err: unknown) => setError(limitHit(err) ?? unsent.say(err)),
    );
  };

  return (
    <div className="stack">
      {typeof error === "object" ? <LimitAlert hit={error} /> : <FormAlert message={error} />}
      {unsent.status}
      {/* Its own line, which wraps: the composer's hint is cut at one. */}
      <p className="muted small">{t("planDiscussion.reapprovalNote")}</p>
      <DraftNotice draft={draft} files={!!th.attachmentLimits} onDiscard={() => ref.current?.focus()} />
      <Composer
        ref={ref}
        label={t("planDiscussion.composerLabel")}
        value={text}
        onChange={setText}
        onSend={send}
        sending={unsent.sending}
        streaming={th.inFlight}
        onStop={mayStop && waiting ? () => {
          setError(undefined);
          cancel.mutate(waiting.id, { onError: (err) => setError(errorMessage(t, err)) });
        } : undefined}
        sendEmpty
        quiet // KIN-277: the page's one main button is its next step (or the decision)
        placeholder={t("planDiscussion.composerPlaceholder")}
        counter={count > max * NEAR ? t("planDiscussion.counter", { n: count, max }) : undefined}
        near={count > max * NEAR}
        over={count > max}
        hint={t("planDiscussion.composerHint")}
        attachments={th.attachmentLimits ? {
          onFiles: (picked) => {
            draft.renew();
            att.add(picked);
          },
          hint: filesHint(t, th.attachmentLimits, i18n.language),
          children: <DraftFiles items={att.items} onRemove={(key) => {
            draft.renew();
            att.remove(key);
          }} disabled={unsent.sending} />,
        } : undefined}
      />
    </div>
  );
}
