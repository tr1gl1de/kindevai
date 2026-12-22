import { useEffect, useLayoutEffect, useRef, useState, type FocusEvent, type ReactNode } from "react";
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

const isLive = (state: string) => WORKING.includes(state) || PLANNING.includes(state);

/**
 * KIN-569: the first read of the requests has not come back yet. A screen that puts their cards first waits for it, so
 * the cards do not push the page down a moment later. A failed or repeated read is not waited for again.
 */
export function useFirstDecisionsRead(d: TaskDetail): boolean {
  const q = useTaskDecisions(d.task.id, isLive(d.task.state));
  return q.isPending && q.errorUpdateCount === 0;
}

/**
 * KIN-481: the agent's decision requests of a task as lines of the talk in the right panel (and the phone's talk
 * screen): each one a card to answer, or what became of it. Read again every few seconds while the task works or a
 * request is open, so an answer given elsewhere (another tab, Telegram) shows by itself; a polite status says when a
 * request comes or closes. `lines` go into the talk by time; `around` (the status, a load error) stands under the list.
 * `quiet`: another place on the screen says the news (KIN-569), so this one says nothing.
 */
export function useDecisionLines(d: TaskDetail, userId: string, openOnly = false, quiet = false): { lines: DecisionLine[]; around: ReactNode } {
  const { t } = useTranslation();
  const q = useTaskDecisions(d.task.id, isLive(d.task.state));
  const list = q.data?.decisions ?? [];
  const canAnswer = !!q.data?.canAnswer;
  const said = useSay(q.data?.decisions, quiet);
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
  // A read after a failed one starts with no error again: what was said stays until a read succeeds (KIN-569), so the
  // page does not jump every few seconds while the server cannot answer.
  const [broken, setBroken] = useState(false);
  const failed = !q.data && !decisionsOff(q.error) && (q.isError || broken);
  if (broken !== failed) setBroken(failed);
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
function useSay(list: AgentDecision[] | undefined, quiet: boolean): string {
  const { t } = useTranslation();
  const [said, setSaid] = useState("");
  const seen = useRef<Map<string, string> | null>(null);
  const later = useRef<number>(undefined);
  useEffect(() => () => window.clearTimeout(later.current), []);
  useEffect(() => {
    if (!list) return;
    const before = seen.current;
    seen.current = new Map(list.map((x) => [x.id, x.state]));
    if (!before || quiet) return;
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
  }, [list, t, quiet]);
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
  // KIN-569: a question of the plan discussion holds no step: without an answer nothing fails.
  const planner = d.stepKey === PLANNER_KEY;
  const closed = d.closedAt ? <> <RelativeTime iso={d.closedAt} /></> : null;
  let status: ReactNode;
  switch (d.state) {
    case "open":
      status = <p>{canAnswer ? t(planner ? "decisions.waitsPlanner" : "decisions.waitsUntil", { time: until }) : t("decisions.waitsOthers", { time: until })}</p>;
      break;
    case "answered":
      status = <p>{d.answeredBy === userId ? t("decisions.answeredByYou") : t("decisions.answeredBySomeone")}{closed}</p>;
      break;
    case "expired":
      status = <p>{t(planner ? "decisions.expiredPlanner" : "decisions.expired")}{closed}</p>;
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
      context={step && (planner ? step : t("decisions.step", { step }))}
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
 * The requests that wait for an answer, where the person looks first: above the tabs of the task's page (the workbench's
 * desk and the classic page) and above the plan chat in the talk (KIN-569). What became of the others is in the talk's
 * history. Both places read the same query. `quiet`: the other place on the screen says the news to screen readers.
 */
export function OpenDecisions({ d, quiet = false }: { d: TaskDetail; quiet?: boolean }) {
  const userId = useMe(true).data?.id ?? "";
  const { lines, around } = useDecisionLines(d, userId, true, quiet);
  const { ref, shown, ...focus } = useKeptFocus(lines.length);
  return (
    <>
      {shown && (
        <div ref={ref} tabIndex={-1} className="stack" {...focus}>
          {lines.map((x) => <div key={x.message.id}>{x.message.body}</div>)}
        </div>
      )}
      {around}
    </>
  );
}

/**
 * An answered card goes away with the focus in it: the focus would fall to the page's body. It stays where the cards
 * stood (WCAG 2.4.3). The box stays once a card stood in it, so there is somewhere to put it.
 */
function useKeptFocus(count: number) {
  const ref = useRef<HTMLDivElement>(null);
  const inside = useRef(false);
  const was = useRef(count);
  const [had, setHad] = useState(false);
  if (count > 0 && !had) setHad(true);
  useLayoutEffect(() => {
    const fewer = count < was.current;
    was.current = count;
    if (fewer && inside.current && (!document.activeElement || document.activeElement === document.body)) ref.current?.focus();
  }, [count]);
  return {
    ref,
    shown: had || count > 0,
    onFocus: () => {
      inside.current = true;
    },
    onBlur: (e: FocusEvent) => {
      if (e.relatedTarget instanceof Node && !e.currentTarget.contains(e.relatedTarget)) inside.current = false;
    },
  };
}
