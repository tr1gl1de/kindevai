import { useCappedWait } from "../../ui/useCappedWait";
import { useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore, type FocusEvent, type ReactNode } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { isApiError, isStepUpCancelled } from "../../api/client";
import type { AgentDecision, TaskDetail } from "../../api/types";
import { DecisionCard, WORDS } from "../../ui/DecisionCard";
import { errorMessage } from "../../ui/errors";
import { ErrorState, FormAlert } from "../../ui/feedback";
import { formatDateTime } from "../../ui/format";
import { RelativeTime } from "../../ui/RelativeTime";
import { TechnicalDetails } from "../../ui/TechnicalDetails";
import { useMe } from "../identity/api";
import { DraftNotice } from "../request/DraftNotice";
import { LeftDrafts } from "../request/LeftDrafts";
import { useDraft } from "../request/useDraft";
import { useLeftDrafts } from "../request/useLeftDrafts";
import { PLANNER_KEY } from "../taskFeed/feed";
import { askHash, placeId } from "../taskFeed/places";
import { SAY_MS, decisionsOff, useAnswerDecision, useTaskDecisions } from "./api";
import { useCardStore } from "./cardState";
import { useSteadyInsert } from "./useSteadyInsert";

/** The runner that kept the session went away (KIN-480 DecisionRunnerLost). */
const RUNNER_LOST = "runner_lost";
/** How much of a new question is read out; the rest is on the card. */
const SAY_CHARS = 100;

const WORKING = ["RUNNING", "VERIFYING", "BLOCKED"];
/** KIN-518: while the plan can still change, the planner may offer options in the plan discussion. */
const PLANNING = ["READY", "AWAITING_APPROVAL"];
const isLive = (state: string) => WORKING.includes(state) || PLANNING.includes(state);

/**
 * KIN-569: the first read of the requests has not come back yet. A screen that puts their cards first waits for it, so
 * the cards do not push the page down a moment later. Only a task that can have a request is waited for, and not for
 * long (cards that come later keep what is in use in place, useSteadyInsert); a failed or repeated read not again.
 */
export function useFirstDecisionsRead(d: TaskDetail): boolean {
  const live = isLive(d.task.state);
  const q = useTaskDecisions(d.task.id, live);
  const waiting = live && q.isPending && q.errorUpdateCount === 0;
  return useCappedWait(waiting);
}

/**
 * KIN-481: the agent's decision requests that wait, each a card to answer. Read again every few seconds while the task
 * works or a request is open, so an answer given elsewhere (another tab, Telegram) shows by itself; a polite status says
 * when a request comes or closes. A request that was open while this view stood stays when it closes under the reader
 * (expired, cancelled, answered elsewhere), with what they typed; only their own answer takes its card away (KIN-569).
 */
function useOpenCards(d: TaskDetail, userId: string): { cards: { id: string; body: ReactNode }[]; around: ReactNode } {
  const { t } = useTranslation();
  const q = useTaskDecisions(d.task.id, isLive(d.task.state));
  const list = q.data?.decisions ?? [];
  const canAnswer = !!q.data?.canAnswer;
  const said = useSay(q.data?.decisions);
  const store = useCardStore();
  useSyncExternalStore(store.subscribe, store.version);
  const [seenOpen, setSeenOpen] = useState<ReadonlySet<string>>(() => new Set());
  const unseen = list.filter((x) => x.state === "open" && !seenOpen.has(x.id));
  if (unseen.length > 0) setSeenOpen(new Set([...seenOpen, ...unseen.map((x) => x.id)]));
  // KIN-609: words that never went keep their card after a reload too, to be read, copied or deleted.
  const written = new Map(useLeftDrafts(userId && `${userId}/decision`).map((w) => [w.place, w.text.trim()]));
  const stays = (x: AgentDecision) => {
    if (x.state === "open") return true;
    const card = store.get(cardKey(userId, x.id));
    // The reader's own answer takes the card away; a read may bring it before the answer to the request itself does.
    const own = card.sent || (card.sending !== undefined && x.answeredBy === userId);
    const words = written.get(wordsPlace(userId, x.id));
    // Words that did not go keep the card, after one's own choice of an option too.
    const unsent = !!words && words !== x.answerText;
    return unsent || (seenOpen.has(x.id) && !(x.state === "answered" && own));
  };
  const steps = new Map((d.execution?.steps ?? []).map((s) => [s.id, s.title]));
  const cards = list.filter(stays).map((x) => ({
    id: x.id,
    body: <Decision taskId={d.task.id} d={x} step={x.stepKey === PLANNER_KEY ? t("decisions.stepPlanner") : steps.get(x.stepId)} canAnswer={canAnswer} userId={userId} onClosed={() => void q.refetch()} />,
  }));
  // A read after a failed one starts with no error again: what was said stays until a read succeeds (KIN-569), so the
  // page does not jump every few seconds while the server cannot answer.
  const [broken, setBroken] = useState(false);
  const failed = !q.data && !decisionsOff(q.error) && (q.isError || broken);
  if (broken !== failed) setBroken(failed);
  return {
    cards,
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

const cardKey = (userId: string, decisionId: string) => `${userId}/${decisionId}`;
const wordsPlace = (userId: string, decisionId: string) => (userId ? `${userId}/decision/${decisionId}` : "");

/** A confirmation's options are the platform's: named in the reader's language; a choice's are the agent's words. */
export function optionLabel(t: TFunction, d: AgentDecision, id: string): string {
  if (d.kind === "confirm" && id === "confirm") return t("decisions.confirm");
  if (d.kind === "confirm" && id === "deny") return t("decisions.deny");
  return d.options.find((o) => o.id === id)?.label ?? id;
}

export function Decision({ taskId, d, step, canAnswer, userId, onClosed }: {
  taskId: string; d: AgentDecision; step?: string; canAnswer: boolean; userId: string; onClosed: () => void;
}) {
  const { t, i18n } = useTranslation();
  const cards = useCardStore();
  const key = cardKey(userId, d.id);
  const draft = useDraft(wordsPlace(userId, d.id));
  const answer = useAnswerDecision(taskId, () => cards.patch(key, { sent: true }));
  const card = useSyncExternalStore(cards.subscribe, () => cards.get(key));
  const send = (option: string, text?: string) => {
    // Read at once, not from the drawn card: a second press in the same moment, here or in the other place, sends nothing.
    if (cards.get(key).sending !== undefined) return;
    cards.patch(key, { sending: text !== undefined ? WORDS : option, failed: undefined });
    // The promise, not the callbacks of mutate(): those are dropped when this card goes while the answer is on its way.
    answer.mutateAsync(text !== undefined ? { decision: d.id, text } : { decision: d.id, option }).then(
      () => {
        // Only words that were the answer are done with; a chosen option leaves what was written.
        if (text !== undefined) draft.delivered(text);
        cards.patch(key, { sending: undefined });
      },
      (e: unknown) => {
        // The step-up prompt said that nothing changed.
        const closed = isApiError(e, "decision_closed");
        const failed = isStepUpCancelled(e) ? undefined : closed ? t("decisions.closedElsewhere") : errorMessage(t, e);
        cards.patch(key, { sending: undefined, failed });
        if (closed) onClosed();
      },
    );
  };
  const pickable = d.state === "open" && canAnswer;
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
      if (planner) {
        status = <p>{t("decisions.cancelledPlanner")}{closed}</p>;
        break;
      }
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
      sending={card.sending}
      words={pickable ? draft.text : ""}
      onWordsChange={draft.setText}
      wordsNotice={pickable ? <DraftNotice draft={draft} /> : <LeftDrafts under={wordsPlace(userId, d.id)} sent={d.answerText} />}
      onAnswer={send}
      onAnswerText={d.kind === "choice" ? (text) => send("", text) : undefined}
      answerText={d.answerText}
      status={status}
      error={<FormAlert message={card.failed} />}
    />
  );
}

/**
 * The requests that wait for an answer have one place, on a phone and on a computer: first on the task's page (KIN-569,
 * KIN-435). The task's chat has a line that leads here (`#ask-…`), and what became of the others.
 */
export function OpenDecisions({ d }: { d: TaskDetail }) {
  const userId = useMe(true).data?.id ?? "";
  const { cards: now, around } = useOpenCards(d, userId);
  const placed = useSteadyInsert(now.map((x) => x.id));
  const lines = now.filter((x) => placed.has(x.id));
  const { ref, shown, ...focus } = useKeptFocus(lines.length);
  return (
    <>
      {shown && (
        <div ref={ref} tabIndex={-1} className="stack" {...focus}>
          {lines.map((x) => <div key={x.id} id={placeId(askHash(x.id))} tabIndex={-1}>{x.body}</div>)}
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
