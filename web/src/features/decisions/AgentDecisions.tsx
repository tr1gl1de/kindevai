import { useEffect, useRef, useState, type ReactNode } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { isApiError, isStepUpCancelled } from "../../api/client";
import type { AgentDecision, TaskDetail } from "../../api/types";
import { DecisionCard, WORDS } from "../../ui/DecisionCard";
import { errorMessage } from "../../ui/errors";
import { ErrorState, FormAlert } from "../../ui/feedback";
import { formatDateTime } from "../../ui/format";
import type { ChatMessage } from "../../ui/MessageList";
import { RelativeTime } from "../../ui/RelativeTime";
import { TechnicalDetails } from "../../ui/TechnicalDetails";
import { useMe } from "../identity/api";
import { SAY_MS, decisionsOff, useAnswerDecision, useTaskDecisions } from "./api";

/** The runner that kept the session went away (KIN-480 DecisionRunnerLost). */
const RUNNER_LOST = "runner_lost";
/** How much of a new question is read out; the rest is on the card. */
const SAY_CHARS = 100;

/** A request as a line of the talk, with its time for the talk's order. */
export interface DecisionLine {
  ms: number;
  message: ChatMessage;
}

const WORKING = ["RUNNING", "VERIFYING", "BLOCKED"];
/** KIN-518: while the plan can still change, the planner may offer options in the plan discussion. */
const PLANNING = ["READY", "AWAITING_APPROVAL"];
/** The step key of a request asked in the plan discussion (not a step of the execution). */
const PLANNER_KEY = "planner";

/**
 * KIN-481: the agent's decision requests of a task as lines of the talk in the right panel (and the phone's talk
 * screen): each one a card to answer, or what became of it. Read again every few seconds while the task works or a
 * request is open, so an answer given elsewhere (another tab, Telegram) shows by itself; a polite status says when a
 * request comes or closes. `lines` go into the talk by time; `around` (the status, a load error) stands under the list.
 */
export function useDecisionLines(d: TaskDetail, userId: string, openOnly = false): { lines: DecisionLine[]; around: ReactNode } {
  const { t } = useTranslation();
  const q = useTaskDecisions(d.task.id, WORKING.includes(d.task.state) || PLANNING.includes(d.task.state));
  const list = q.data?.decisions ?? [];
  const canAnswer = !!q.data?.canAnswer;
  const said = useSay(q.data?.decisions);
  const steps = new Map((d.execution?.steps ?? []).map((s) => [s.id, s.title]));
  const lines = list.filter((x) => !openOnly || x.state === "open").map((x) => ({
    ms: Date.parse(x.createdAt) || 0,
    message: {
      id: `decision-${x.id}`,
      author: "notice",
      authorName: t("chat.agent"),
      text: x.question,
      body: <Decision taskId={d.task.id} d={x} step={x.stepKey === PLANNER_KEY ? t("decisions.stepPlanner") : steps.get(x.stepId)} canAnswer={canAnswer} userId={userId} onClosed={() => void q.refetch()} />,
    } satisfies ChatMessage,
  }));
  const failed = q.isError && !q.data && !decisionsOff(q.error);
  return {
    lines,
    around: (
      <>
        {failed && <ErrorState message={t("decisions.loadFailed")} onRetry={() => void q.refetch()} />}
        <output className="visually-hidden">{said}</output>
      </>
    ),
  };
}

/**
 * What a screen reader hears when a request comes or closes — not what was there when the talk opened: nothing is known
 * until the first answer of the server (`list` undefined). Several changes in one read are said together, a new question
 * first.
 */
function useSay(list: AgentDecision[] | undefined): string {
  const { t } = useTranslation();
  const [said, setSaid] = useState("");
  const seen = useRef<Map<string, string> | null>(null);
  const later = useRef<number>(undefined);
  useEffect(() => () => window.clearTimeout(later.current), []);
  useEffect(() => {
    if (!list) return;
    const before = seen.current;
    seen.current = new Map(list.map((x) => [x.id, x.state]));
    if (!before) return;
    const say = (words: string) => {
      setSaid("");
      window.clearTimeout(later.current);
      later.current = window.setTimeout(() => setSaid(words), SAY_MS);
    };
    const asked: string[] = [];
    const closed: string[] = [];
    for (const x of list) {
      const was = before.get(x.id);
      if (was === x.state) continue;
      if (x.state === "open" && was === undefined) {
        const q = x.question.replace(/\s+/g, " ").trim();
        asked.push(t("decisions.announceNew", { question: q.length > SAY_CHARS ? `${q.slice(0, SAY_CHARS).trimEnd()}…` : q }));
      } else if (x.state === "answered") {
        closed.push(x.answerText ? t("decisions.announceAnsweredWords") : t("decisions.announceAnswered", { option: optionLabel(t, x, x.answer ?? "") }));
      } else if (x.state === "expired") closed.push(t("decisions.announceExpired"));
      else if (x.state === "cancelled") closed.push(t("decisions.announceCancelled"));
    }
    const text = [...asked, ...closed].join(" ");
    if (text) say(text);
  }, [list, t]);
  return said;
}

/** A confirmation's options are the platform's: named in the reader's language; a choice's are the agent's words. */
function optionLabel(t: TFunction, d: AgentDecision, id: string): string {
  if (d.kind === "confirm" && id === "confirm") return t("decisions.confirm");
  if (d.kind === "confirm" && id === "deny") return t("decisions.deny");
  return d.options.find((o) => o.id === id)?.label ?? id;
}

function Decision({ taskId, d, step, canAnswer, userId, onClosed }: {
  taskId: string; d: AgentDecision; step?: string; canAnswer: boolean; userId: string; onClosed: () => void;
}) {
  const { t, i18n } = useTranslation();
  const answer = useAnswerDecision(taskId);
  const [failed, setFailed] = useState<string | undefined>();
  const [sending, setSending] = useState<string | undefined>();
  // Set at once, before React shows the answer as being sent: a second press in the same moment sends nothing more.
  const busy = useRef(false);
  const send = (option: string, text?: string) => {
    if (busy.current) return;
    busy.current = true;
    setFailed(undefined);
    setSending(text !== undefined ? WORDS : option);
    answer.mutate(text !== undefined ? { decision: d.id, text } : { decision: d.id, option }, {
      onSettled: () => {
        busy.current = false;
        setSending(undefined);
      },
      onError: (e) => {
        if (isStepUpCancelled(e)) return; // the prompt said that nothing changed
        if (isApiError(e, "decision_closed")) {
          setFailed(t("decisions.closedElsewhere"));
          onClosed();
          return;
        }
        setFailed(errorMessage(t, e));
      },
    });
  };
  const until = formatDateTime(d.expiresAt, i18n.language);
  const closed = d.closedAt ? <> <RelativeTime iso={d.closedAt} /></> : null;
  let status: ReactNode;
  switch (d.state) {
    case "open":
      status = <p>{canAnswer ? t("decisions.waitsUntil", { time: until }) : t("decisions.waitsOthers", { time: until })}</p>;
      break;
    case "answered":
      status = <p>{d.answeredBy === userId ? t("decisions.answeredByYou") : t("decisions.answeredBySomeone")}{closed}</p>;
      break;
    case "expired":
      status = <p>{t("decisions.expired")}{closed}</p>;
      break;
    case "cancelled":
      status = d.reason === RUNNER_LOST ? <p>{t("decisions.cancelledRunnerLost")}{closed}</p> : (
        <>
          <p>{t("decisions.cancelled")}{closed}</p>
          {d.reason && <TechnicalDetails>{d.reason}</TechnicalDetails>}
        </>
      );
      break;
  }
  return (
    <DecisionCard
      heading={d.state === "open"
        ? d.kind === "confirm" ? t("decisions.headingConfirm") : t("decisions.heading")
        : d.kind === "confirm" ? t("decisions.headingConfirmClosed") : t("decisions.headingClosed")}
      context={step && (d.stepKey === PLANNER_KEY ? step : t("decisions.step", { step }))}
      question={d.question}
      options={d.options.map((o) => ({ ...o, label: optionLabel(t, d, o.id) }))}
      recommended={d.recommended}
      state={d.state}
      answer={d.answer}
      canAnswer={canAnswer}
      sending={sending}
      onAnswer={send}
      onAnswerText={d.kind === "choice" ? (text) => send("", text) : undefined}
      answerText={d.answerText}
      status={status}
      error={<FormAlert message={failed} />}
    />
  );
}

/**
 * The classic task page (no right panel): the requests that wait for an answer stand above its tabs, so the person sees
 * and answers them without looking for the talk. What became of the others is in the workbench's talk.
 */
export function OpenDecisions({ d }: { d: TaskDetail }) {
  const userId = useMe(true).data?.id ?? "";
  const { lines, around } = useDecisionLines(d, userId, true);
  return (
    <>
      {lines.map((x) => <div key={x.message.id}>{x.message.body}</div>)}
      {around}
    </>
  );
}
