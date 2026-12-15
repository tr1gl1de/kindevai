import type { TFunction } from "i18next";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useRef, useState, type FormEvent, type KeyboardEvent, type RefObject } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Approval, DiscussionMessage, DiscussionThread } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { TextAreaField } from "../../ui/Field";
import { Spinner } from "../../ui/Spinner";
import { ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { RelativeTime } from "../../ui/RelativeTime";
import { useMe } from "../identity/api";
import { AttemptThinking } from "../thinking/ThinkingBlock";
import { revisionPath } from "../tasks/api";
import { isOpen, limitHit, useDiscussion, usePostMessage, useRetryMessage, type LimitHit } from "./api";
import { MessageArtifacts } from "../artifacts/ArtifactsPanel";
import { AttachmentPicker, MessageAttachments, useDraftAttachments } from "./Attachments";
import { plainText } from "./plainText";
import { Markdown } from "../../ui/Markdown";
import "./planDiscussion.css";
import { useHighlightNew } from "../../ui/useHighlightNew";
import { agentLabel } from "../../ui/labels";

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
  /** Opened from a notification (KIN-145): once the thread loads, scroll to the latest message and focus it. */
  focusLatest?: boolean;
}

/**
 * The plan discussion with the AI (KIN-44 over the KIN-43 API): the thread, the state of each message, revisions the
 * answers created and a composer for the Owner and project admins. Message texts are untrusted and shown as text.
 */
export function DiscussionPanel({ taskId, currentRevision, canManage, approvals, level = 3, focusLatest, plain }: DiscussionPanelProps) {
  const { t } = useTranslation();
  const q = useDiscussion(taskId);
  const titleId = useId();
  const H = level === 2 ? "h2" : "h3";
  const root = useRef<HTMLElement>(null);
  useRefreshOnNews(taskId, q.data);
  useFocusLatest(root, focusLatest === true && q.data !== undefined);

  return (
    <section ref={root} aria-labelledby={titleId} className={`discussion ${level === 2 ? "page-section" : "card"}`}>
      <H id={titleId} tabIndex={-1}>
        {t("planDiscussion.title")}
      </H>
      <p className="muted">{t("planDiscussion.intro")}</p>
      {q.data ? (
        <>
          {/* A failed background poll keeps the thread and the draft; polling goes on and recovers by itself. */}
          {q.isError && <p className="card warn">{t("planDiscussion.refreshFailed")}</p>}
          <Thread level={level} taskId={taskId} th={q.data} currentRevision={currentRevision} canManage={canManage} approvals={approvals} plain={plain} />
        </>
      ) : q.isError ? (
        <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : (
        <Loading label={t("planDiscussion.loading")} />
      )}
    </section>
  );
}

/**
 * Once, when the thread is first shown: scroll its latest message into view and move focus to it (the heading when
 * the thread is empty), so a notification lands on the conversation. Later polls never move focus.
 */
function useFocusLatest(root: RefObject<HTMLElement | null>, ready: boolean) {
  const done = useRef(false);
  useEffect(() => {
    if (!ready || done.current || !root.current) return;
    done.current = true;
    // The user is already typing or choosing something (the thread loaded late): leave their focus alone.
    if (document.activeElement?.matches("input, textarea, select, [contenteditable='true']")) return;
    const target =
      root.current.querySelector<HTMLElement>(".discussion-list > li:last-child") ??
      root.current.querySelector<HTMLElement>("h2, h3");
    if (!target) return;
    if (!target.hasAttribute("tabindex")) target.setAttribute("tabindex", "-1"); // focusable by script only
    target.scrollIntoView?.({ block: "center" });
    target.focus({ preventScroll: true });
  }, [ready, root]);
}

/** A new answer or notice may have changed the plan: refresh the task and its approvals. */
export function useRefreshOnNews(taskId: string, th: DiscussionThread | undefined) {
  const qc = useQueryClient();
  // Only an answer, a notice or a message that ended can change the plan; PENDING → DELIVERED cannot.
  const settled = th?.messages.filter((m) => m.role !== "user" || m.status === "ANSWERED" || m.status === "FAILED") ?? [];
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

function Thread({ level, taskId, th, currentRevision, canManage, approvals, plain }: {
  level: 2 | 3;
  taskId: string;
  th: DiscussionThread;
  currentRevision: number;
  canManage?: boolean;
  approvals?: Approval[];
  plain?: boolean;
}) {
  const { t } = useTranslation();
  const me = useMe(true);
  const retryable = retryableId(th);
  const logLabel = t("planDiscussion.messages");
  const listRef = useRef<HTMLOListElement>(null);
  useHighlightNew(listRef, th.messages.map((m) => m.id));
  return (
    <>
      {th.messages.length === 0 ? (
        // KIN-188: a chat nobody can write in says only why (in the footer).
        th.canWrite && <p className="discussion-empty">{t("planDiscussion.empty")}</p>
      ) : (
        <div role="log" aria-label={logLabel} className="discussion-log">
          <ol ref={listRef} className="plain-list discussion-list">
            {th.messages.map((m) => (
              <MessageItem key={m.id} level={level} m={m} mine={m.author === me.data?.id} taskId={taskId} retryable={m.id === retryable} plain={plain}
                currentRevision={currentRevision} approvals={approvals} canDeleteFiles={th.canDeleteAttachments} />
            ))}
          </ol>
        </div>
      )}
      <ThreadFooter taskId={taskId} th={th} canManage={canManage} />
    </>
  );
}

/**
 * What follows the messages: how many were used, whether the AI is answering, and the composer — or why the viewer
 * cannot write (read-only, closed). Also under the task page's timeline (KIN-159).
 */
export function ThreadFooter({ taskId, th, canManage }: { taskId: string; th: DiscussionThread; canManage?: boolean }) {
  const { t } = useTranslation();
  return (
    <>
      {th.canWrite && <p className="muted">{t("planDiscussion.used", { used: th.used, max: th.limits.maxMessagesPerPlan })}</p>}
      {th.inFlight && (
        <p className="line" aria-live="polite">
          <Spinner size="sm" /> {t("planDiscussion.inFlight")}
        </p>
      )}
      {th.running && <AttemptThinking taskId={taskId} stepId={th.running.stepId} fence={th.running.fence} agent={th.running.agent} live />}
      {th.canWrite ? (
        <Composer taskId={taskId} th={th} />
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
        <Badge>{t("planDiscussion.aboutRevision", { n: m.planRevision })}</Badge>
        {m.role === "user" && (
          <Badge className={`discussion-status status-${m.status}`}>
            {isOpen(m) && <Spinner size="sm" />}
            {t(`planDiscussion.status.${m.status}`)}
          </Badge>
        )}
      </div>
      {plain ? (
        m.text && <p className="discussion-text">{plainText(m.text, t("planDiscussion.codeLeftOut"))}</p>
      ) : m.role === "assistant" ? (
        <Markdown text={m.text} fold={{ json: t("planDiscussion.planJson") }} />
      ) : (
        m.text && <p className="discussion-text">{m.text}</p>
      )}
      {m.attachments && m.attachments.length > 0 && <MessageAttachments taskId={taskId} files={m.attachments} canDelete={canDeleteFiles} />}
      {m.artifacts && m.artifacts.length > 0 && <MessageArtifacts taskId={taskId} files={m.artifacts} />}
      {m.status === "FAILED" && m.reason && <p className="field-error">{m.reason}</p>}
      {retryable && <RetryButton taskId={taskId} id={m.id} />}
    </li>
  );
}

/**
 * What the agent did about a merge conflict (KIN-389), in plain words in the reader's language: what clashed, how it was
 * resolved, what was tested; or why it stopped and what the person can do. File names only as a folded list, never code.
 */
function ConflictNotice({ m }: { m: DiscussionMessage }) {
  const { t } = useTranslation();
  const d = m.details ?? {};
  const files = (d.files ?? "").split(", ").filter(Boolean);
  const base = d.base ?? "dev";
  const pr = d.pullRequest ?? "";
  const branch = d.branch ?? "";
  const resolved = m.notice === "conflict_resolved";
  return (
    <div className={resolved ? "card" : "card warn"}>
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
        <details>
          <summary>{t("planDiscussion.notices.conflict_files", { count: files.length })}</summary>
          <ul>
            {files.map((f) => (
              <li key={f}>{f}</li>
            ))}
          </ul>
        </details>
      )}
    </div>
  );
}

const rejectedPrefix = "the proposed plan was not accepted: ";

function noticeText(t: TFunction, m: DiscussionMessage): string {
  switch (m.notice) {
    case "plan_rejected":
      return t("planDiscussion.notices.plan_rejected", {
        reason: m.text.startsWith(rejectedPrefix) ? m.text.slice(rejectedPrefix.length) : m.text,
      });
    case "plan_outdated":
    case "plan_not_applied":
      return t(`planDiscussion.notices.${m.notice}`);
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
    <article aria-labelledby={titleId} className={`card discussion-revision${replaced ? "" : " discussion-revision-current"}`}>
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

function RetryButton({ taskId, id }: { taskId: string; id: string }) {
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

function Composer({ taskId, th }: { taskId: string; th: DiscussionThread }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const post = usePostMessage(taskId);
  const [text, setText] = useState("");
  const [submitted, setSubmitted] = useState(false);
  const [error, setError] = useState<LimitHit | string>();
  const ref = useRef<HTMLTextAreaElement>(null);
  const max = th.limits.maxMessageChars;
  const count = chars(text);
  const att = useDraftAttachments(taskId, th.attachmentLimits, th.drafts);

  const fieldError = (v: string) => {
    const n = chars(v.trim());
    if (n === 0 && att.ids.length === 0) return t("planDiscussion.required");
    if (n > max) return t("planDiscussion.limits.message_too_long", { limit: max });
    return undefined;
  };
  const invalid = submitted && !att.busy && !att.failed ? fieldError(text) : undefined;

  const submit = (e?: FormEvent) => {
    e?.preventDefault();
    if (post.isPending) return;
    setSubmitted(true);
    setError(undefined);
    if (!att.busy && !att.failed && fieldError(text)) {
      ref.current?.focus();
      return;
    }
    if (att.busy || att.failed) {
      setError(t(att.busy ? "planDiscussion.attachments.stillUploading" : "planDiscussion.attachments.removeFailedFirst"));
      return;
    }
    const ids = att.ids;
    post.mutate({ text: text.trim(), attachments: ids }, {
      onSuccess: () => {
        setText("");
        att.sent(ids);
        setSubmitted(false);
        notify(t("planDiscussion.sent"));
      },
      onError: (err) => setError(limitHit(err) ?? errorMessage(t, err)),
    });
  };
  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) submit();
  };

  return (
    <form noValidate className="discussion-composer" onSubmit={submit}>
      <FormAlert message={invalid ? t("form.summary", { count: 1 }) : typeof error === "string" ? error : undefined} />
      {typeof error === "object" && <LimitAlert hit={error} />}
      <TextAreaField
        ref={ref}
        label={t("planDiscussion.composerLabel")}
        hint={t("planDiscussion.composerHint")}
        error={invalid}
        rows={4}
        value={text}
        onKeyDown={onKeyDown}
        onChange={(e) => setText(e.target.value)}
      />
      {th.attachmentLimits && (
        <AttachmentPicker items={att.items} onAdd={att.add} onRemove={att.remove} limits={th.attachmentLimits}
          disabled={post.isPending} />
      )}
      <div className="row discussion-actions">
        <span className={`discussion-counter${count > max ? " over" : ""}`}>
          {t("planDiscussion.counter", { n: count, max })}
        </span>
        {/* KIN-277: the page's one main button is its next step (or the decision), so this one is plain. */}
        <Button type="submit" loading={post.isPending} loadingText={t("planDiscussion.sending")}>
          {t("planDiscussion.send")}
        </Button>
      </div>
    </form>
  );
}
