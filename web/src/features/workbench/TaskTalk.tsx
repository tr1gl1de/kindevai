import { useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { TaskDetail } from "../../api/types";
import { Button } from "../../ui/Button";
import { TextAreaField } from "../../ui/Field";
import { ErrorState, FormAlert } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { RelativeTime } from "../../ui/RelativeTime";
import { Skeleton } from "../../ui/Skeleton";
import { DiscussionPanel } from "../planDiscussion/DiscussionPanel";
import { limitHit, useDiscussion } from "../planDiscussion/api";
import { useTask } from "../tasks/queries";
import { AttemptThinking } from "../thinking/ThinkingBlock";
import { useAgentNotes, usePostAgentNote, type AgentNote } from "./notesApi";

const WORKING = ["RUNNING", "VERIFYING", "BLOCKED"];

/**
 * The conversation with the agent about one task (KIN-394; owner, 15.12.2026: "a dialogue about the task in a chat with
 * the AI agent"): the plan chat while the plan may change; while the agent works, what it thinks now (KIN-371) and the
 * messages to it, each saying when the agent reads or read it (KIN-398). Knows nothing of where it stands: the right
 * panel on a computer, a screen of its own on a phone (KIN-395). The agent's and the people's words are text only.
 */
export function TaskTalk({ taskId, userId, heading = true }: { taskId: string; userId: string; heading?: boolean }) {
  const { t } = useTranslation();
  const q = useTask(taskId);
  const titleId = useId();
  // As a screen of its own the page's heading names it already: no second one.
  return (
    <section className="stack wb-talk" {...(heading ? { "aria-labelledby": titleId } : { "aria-label": t("workbench.talkTitle") })}>
      {heading && <h2 id={titleId}>{t("workbench.talkTitle")}</h2>}
      {q.isPending ? (
        <Skeleton variant="card" />
      ) : q.isError ? (
        <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : (
        <Talk d={q.data} userId={userId} />
      )}
    </section>
  );
}

function Talk({ d, userId }: { d: TaskDetail; userId: string }) {
  const { t } = useTranslation();
  const working = WORKING.includes(d.task.state);
  // The plan chat stands while the plan may change, and after only when somebody wrote in it: an empty closed chat is noise.
  const planOpen = d.task.state === "READY" || d.task.state === "AWAITING_APPROVAL";
  const chat = useDiscussion(d.task.id, !!d.revision && !planOpen);
  const running = (d.execution?.steps ?? []).flatMap((s) => {
    const a = s.attempts.at(-1);
    return a && a.state === "RUNNING" ? [{ s, a }] : [];
  });
  return (
    <>
      {!d.revision && !working && <p className="muted">{t("workbench.talkNoPlan")}</p>}
      {d.revision && (planOpen || (chat.data?.messages.length ?? 0) > 0) && (
        <DiscussionPanel taskId={d.task.id} currentRevision={d.task.planRevision} canManage={d.canManage} level={3} />
      )}
      {running.map(({ s, a }) => (
        <div key={`${s.id}/${a.fence}`} className="stack">
          <p className="muted small">{t("workbench.talkNow", { step: s.title })}</p>
          <AttemptThinking taskId={d.task.id} stepId={s.id} fence={a.fence} agent={a.agent} live />
        </div>
      ))}
      <Notes taskId={d.task.id} working={working} userId={userId} quiet={!planOpen && (chat.data?.messages.length ?? 0) === 0 && running.length === 0} />
    </>
  );
}

/** The messages to the agent while it works, and the field to write one. */
function Notes({ taskId, working, userId, quiet }: { taskId: string; working: boolean; userId: string; quiet: boolean }) {
  const { t } = useTranslation();
  const q = useAgentNotes(taskId, working);
  const me = userId;
  if (q.isPending) return working ? <Skeleton /> : null;
  if (q.isError && !q.data) {
    if (isApiError(q.error, "forbidden")) return null;
    return <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />;
  }
  const { notes, canWrite, maxMessageChars } = q.data;
  // Nothing else stands in the talk: one line says so, never an empty panel.
  if (notes.length === 0 && !canWrite) return quiet ? <p className="muted">{t("workbench.talkQuiet")}</p> : null;
  return (
    <div className="stack">
      {q.isError && <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />}
      {notes.length > 0 && (
        <ol className="plain-list stack wb-notes" aria-label={t("workbench.notesTitle")}>
          {notes.map((n) => (
            <Note key={n.id} n={n} mine={n.author === me} />
          ))}
        </ol>
      )}
      {canWrite && <NoteForm taskId={taskId} max={maxMessageChars} />}
    </div>
  );
}

function Note({ n, mine }: { n: AgentNote; mine: boolean }) {
  const { t } = useTranslation();
  return (
    <li className="card wb-note">
      <p className="muted small">
        {mine ? t("workbench.noteYou") : t("workbench.noteSomeone")} · <RelativeTime iso={n.createdAt} />
      </p>
      <p className="wb-note-text">{n.text}</p>
      <p className="small">
        {!n.read
          ? t("workbench.noteNext")
          : n.read.attempt === 0
            ? t("workbench.noteReading", { step: n.read.stepTitle })
            : t("workbench.noteRead", { step: n.read.stepTitle, n: n.read.attempt })}
      </p>
    </li>
  );
}

function NoteForm({ taskId, max }: { taskId: string; max: number }) {
  const { t } = useTranslation();
  const post = usePostAgentNote(taskId);
  const [text, setText] = useState("");
  const [wrong, setWrong] = useState<string | undefined>();
  const [failed, setFailed] = useState<string | undefined>();
  const id = useId();
  const submit = (e: FormEvent) => {
    e.preventDefault();
    const value = text.trim();
    if (!value) {
      setWrong(t("workbench.noteEmpty"));
      document.getElementById(id)?.focus();
      return;
    }
    if ([...value].length > max) { // characters, as the server counts
      setWrong(t("workbench.noteTooLong", { max }));
      document.getElementById(id)?.focus();
      return;
    }
    setWrong(undefined);
    setFailed(undefined);
    post.mutate(value, {
      onSuccess: () => setText(""),
      onError: (err) => {
        const limit = limitHit(err);
        setFailed(limit ? t(`planDiscussion.limits.${limit.code}`, { limit: limit.limit, minutes: Math.max(1, Math.ceil(limit.retryAfterSec / 60)) })
          : errorMessage(t, err));
      },
    });
  };
  return (
    <form className="stack" onSubmit={submit} noValidate>
      <TextAreaField id={id} label={t("workbench.noteLabel")} hint={t("workbench.noteHint", { max })} error={wrong} value={text}
        onChange={(e) => {
          setText(e.target.value);
          if (wrong) setWrong(undefined);
        }} rows={3} />
      <FormAlert message={failed} />
      <div className="actions">
        <Button type="submit" loading={post.isPending} loadingText={t("workbench.noteSending")}>
          {t("workbench.noteSend")}
        </Button>
      </div>
    </form>
  );
}
