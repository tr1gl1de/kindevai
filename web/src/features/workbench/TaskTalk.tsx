import { useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import type { TaskDetail } from "../../api/types";
import { Button } from "../../ui/Button";
import { TextAreaField } from "../../ui/Field";
import { ErrorState, FormAlert } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { RelativeTime } from "../../ui/RelativeTime";
import { Icon } from "../../ui/Icon";
import { agentIcon } from "../../ui/icons";
import { Skeleton } from "../../ui/Skeleton";
import { DiscussionPanel } from "../planDiscussion/DiscussionPanel";
import { limitHit, useDiscussion } from "../planDiscussion/api";
import { plainText } from "../planDiscussion/plainText";
import { useTask } from "../tasks/queries";
import { AttemptThinking } from "../thinking/ThinkingBlock";
import { useAgentNotes, usePostAgentNote } from "./notesApi";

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
    <section className={heading ? "stack wb-talk" : "stack wb-talk wb-talk-screen"} {...(heading ? { "aria-labelledby": titleId } : { "aria-label": t("workbench.talkTitle") })}>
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
  // While the plan may change the talk is the plan chat, with its own history and field.
  const planOpen = d.task.state === "READY" || d.task.state === "AWAITING_APPROVAL";
  if (planOpen && d.revision) return <DiscussionPanel taskId={d.task.id} currentRevision={d.task.planRevision} canManage={d.canManage} level={3} plain />;
  if (!d.revision && !WORKING.includes(d.task.state)) return <p className="muted">{t("workbench.talkNoPlan")}</p>;
  return <History d={d} userId={userId} />;
}

interface Said {
  key: string;
  at: string;
  who: "you" | "someone" | "agent";
  /** What the agent's line is: an answer in the plan chat or a step's report. */
  label?: string;
  text: string;
  foot?: string;
}


/**
 * Everything said about the task once the plan is fixed (KIN-399), oldest first: the plan chat, the messages to the agent
 * with when it read them, and each step's report as the agent's own line; what the agent thinks now while it works; the
 * field to write to it. People's and agents' words are text only.
 */
function History({ d, userId }: { d: TaskDetail; userId: string }) {
  const { t } = useTranslation();
  const working = WORKING.includes(d.task.state);
  const chat = useDiscussion(d.task.id, !!d.revision);
  const notes = useAgentNotes(d.task.id, working);
  const running = (d.execution?.steps ?? []).flatMap((s) => {
    const a = s.attempts.at(-1);
    return a && a.state === "RUNNING" ? [{ s, a }] : [];
  });
  const said: Said[] = [];
  const hidden = t("planDiscussion.codeLeftOut");
  for (const m of chat.data?.messages ?? []) {
    if (m.role === "system") continue;
    said.push(m.role === "user"
      ? { key: `chat-${m.id}`, at: m.createdAt, who: m.author === userId ? "you" : "someone", text: m.text, foot: t("workbench.talkAboutPlan") }
      : { key: `chat-${m.id}`, at: m.createdAt, who: "agent", label: t("workbench.talkAnswer"), text: m.text });
  }
  for (const n of notes.data?.notes ?? []) {
    said.push({ key: `note-${n.id}`, at: n.createdAt, who: n.author === userId ? "you" : "someone", text: n.text,
      foot: !n.read ? t("workbench.noteNext") : n.read.attempt === 0 ? t("workbench.noteReading", { step: n.read.stepTitle })
        : t("workbench.noteRead", { step: n.read.stepTitle, n: n.read.attempt }) });
  }
  for (const s of d.execution?.steps ?? []) {
    const done = [...s.attempts].reverse().find((a) => a.state === "SUCCEEDED" && a.role !== "reviewer" && a.role !== "publisher");
    if (s.report && done) said.push({ key: `report-${s.id}`, at: done.finishedAt ?? done.startedAt, who: "agent", label: t("workbench.talkStepDone", { step: s.title }), text: s.report });
  }
  // Every line without code (owner, 15.12.2026), in time order; a line without a time goes first, ties keep their order.
  const shown = said
    .map((x, i) => ({ ...x, text: plainText(x.text, hidden), i, ms: Date.parse(x.at) || 0 }))
    .filter((x) => x.text !== "")
    .sort((x, y) => x.ms - y.ms || x.i - y.i);
  const loading = (!!d.revision && chat.isPending) || notes.isPending;
  const failed = [chat, notes].find((q) => q.isError && !q.data);
  return (
    <>
      {loading && shown.length === 0 ? (
        <Skeleton />
      ) : shown.length === 0 ? (
        <p className="muted">{t(working ? "workbench.talkEmptyWorking" : "workbench.talkEmptyDone")}</p>
      ) : (
        <ol className="plain-list stack wb-history" aria-label={t("workbench.talkHistory")}>
          {shown.map((x) => (
            <li key={x.key} className="card wb-said" data-who={x.who}>
              <p className="muted small">
                {x.who === "agent" ? x.label : x.who === "you" ? t("workbench.noteYou") : t("workbench.noteSomeone")} · <RelativeTime iso={x.at} />
              </p>
              <p className="wb-note-text">{x.text}</p>
              {x.foot && <p className="small">{x.foot}</p>}
            </li>
          ))}
        </ol>
      )}
      {failed && <ErrorState message={errorMessage(t, failed.error)} onRetry={() => void failed.refetch()} />}
      {/* The agent's current turn: what it works on and what it thinks, together, as the last line of the talk. */}
      {running.map(({ s, a }) => (
        <div key={`${s.id}/${a.fence}`} className="card wb-said wb-turn" data-who="agent">
          <p className="line">
            <Icon of={agentIcon} size={16} />
            <span>{t("workbench.talkWorkingOn", { step: s.title })}</span>
          </p>
          <AttemptThinking taskId={d.task.id} stepId={s.id} fence={a.fence} agent={a.agent} live />
        </div>
      ))}
      {notes.data?.canWrite && <NoteForm taskId={d.task.id} max={notes.data.maxMessageChars} />}
    </>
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
