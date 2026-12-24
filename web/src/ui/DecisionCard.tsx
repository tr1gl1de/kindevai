import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode, type Ref } from "react";
import { useTranslation } from "react-i18next";
import { Badge, type Tone } from "./Badge";
import { BareButton, Button } from "./Button";
import { Field } from "./Field";
import { TextArea } from "./Input";
import { Icon } from "./Icon";
import { decisionsIcon, doneIcon } from "./icons";
import { Spinner } from "./Spinner";

/** One option of a decision: its label and an optional detail, both untrusted text. */
export interface DecisionCardOption {
  id: string;
  label: string;
  detail?: string;
}

export type DecisionCardState = "open" | "answered" | "expired" | "cancelled";

export interface DecisionCardProps {
  /** What the card is, in the reader's words ("The agent asks you"). */
  heading: string;
  /** Under the heading: what it is about (the step). */
  context?: ReactNode;
  /** The agent's question: untrusted, shown as text with its line breaks. */
  question: string;
  options: DecisionCardOption[];
  /** The option the agent recommends: marked in words, never chosen in advance. */
  recommended?: string;
  state: DecisionCardState;
  /** The option answered. */
  answer?: string;
  /** The reader may answer an open request: the options are buttons. */
  canAnswer: boolean;
  /** The option whose answer is on its way: the others take no press. */
  sending?: string;
  onAnswer?: (id: string) => void;
  /** KIN-515: the reader may answer in their own words instead (a choice only): a text field and Send under the options. */
  onAnswerText?: (text: string) => void;
  /** The reader's own words an answered request was closed with: shown as plain text. */
  answerText?: string;
  /** The reader's unsent words, when they are kept outside the card (it may go away under the writer). */
  words?: string;
  onWordsChange?: (text: string) => void;
  /** Said by the words, sent or not: that they were restored, or are not kept (KIN-609). */
  wordsNotice?: ReactNode;
  /** The longest answer the server takes, in characters. */
  textLimit?: number;
  /** The last line: until when it waits, who answered and when, why it closed. */
  status?: ReactNode;
  /** What went wrong with an answer (feedback FormAlert). */
  error?: ReactNode;
}

/** `sending` while an answer in words is on its way (not an option id: those are lowercase). */
export const WORDS = "text:";

const TONE: Record<DecisionCardState, Tone> = { open: "warning", answered: "success", expired: "neutral", cancelled: "neutral" };

/**
 * The shell of every decision a person is asked for (KIN-486): the stamp and the heading on the warning band while it
 * waits, then what the caller puts under it. A question (DecisionCard), a plan and a merge (the approval page) wear it.
 */
export function DecisionShell({ ref, state, heading, headingId, level, headingRef, context, badge, className, children }: {
  ref?: Ref<HTMLElement>;
  state: DecisionCardState;
  heading: ReactNode;
  headingId: string;
  /** For a decision that is a part of a page: its title is a heading of this level. */
  level?: 2 | 3;
  headingRef?: Ref<HTMLSpanElement>;
  context?: ReactNode;
  /** What became of it once it no longer waits; what else is known while it does (a merge's CI). */
  badge?: ReactNode;
  className?: string;
  children: ReactNode;
}) {
  const Heading = level ? (`h${level}` as const) : "span";
  return (
    <section ref={ref} className={["decision-card", className].filter(Boolean).join(" ")} data-state={state} aria-labelledby={headingId}>
      <header className="decision-card-head">
        <span className="decision-card-stamp" aria-hidden="true">
          <Icon of={decisionsIcon} size={20} />
        </span>
        <div className="decision-card-title">
          <Heading id={headingId} ref={headingRef as Ref<HTMLHeadingElement>} tabIndex={headingRef ? -1 : undefined} className="decision-card-heading">{heading}</Heading>
          {context && <span className="decision-card-context">{context}</span>}
        </div>
        {badge}
      </header>
      {children}
    </section>
  );
}

/**
 * A question the agent asks the person while it works (KIN-481), as a card in the chat: the stamp and the heading, the
 * question in the agent's words, the options as a ballot of full-width rows, then what became of it.
 * Nothing is chosen in advance and no option looks like the primary one, a confirmation of something destructive
 * included: the recommended option carries the word "Recommended" in its name (WCAG 1.4.1), not the emphasis.
 * The options are a group named by the question; each is one button named by its label (and the mark "Recommended"),
 * with the detail beside it as the description, so a long detail never lengthens the name (WCAG 2.5.3 holds: the visible
 * text of the button is its whole name). The button's ::after stretches over the option's row. While an answer
 * is sent the others are `aria-disabled` (they keep the focus, ux.md). A closed request lists the options as text with
 * the chosen one marked in words. Every text of the agent is text, never markup.
 */
export function DecisionCard({ heading, context, question, options, recommended, state, answer, canAnswer, sending, onAnswer,
  onAnswerText, answerText, words: kept, onWordsChange, wordsNotice, textLimit = 2000, status, error }: DecisionCardProps) {
  const { t } = useTranslation();
  const id = useId();
  const [own, setOwn] = useState("");
  const words = kept ?? own;
  const setWords = onWordsChange ?? setOwn;
  // Typed but never sent, and the request closed: still there to read and copy.
  const unsent = state !== "open" && words.trim() !== "" && words.trim() !== answerText;
  const open = state === "open";
  const pickable = open && canAnswer && !!onAnswer;
  // The focus was in the card (a button pressed): when the buttons go away (answered, closed elsewhere) it would fall to
  // the page's body; it moves to the line that says what became of the request, or to the heading (WCAG 2.4.3).
  const inside = useRef(false);
  const statusRef = useRef<HTMLDivElement>(null);
  const headingRef = useRef<HTMLSpanElement>(null);
  const card = useRef<HTMLElement>(null);
  useEffect(() => {
    const el = card.current;
    if (!el) return;
    const enter = () => {
      inside.current = true;
    };
    // A focused button that is removed blurs without a new target: the focus is still the card's to place.
    const leave = (e: FocusEvent) => {
      if (e.relatedTarget instanceof Node && !el.contains(e.relatedTarget)) inside.current = false;
    };
    el.addEventListener("focusin", enter);
    el.addEventListener("focusout", leave);
    return () => {
      el.removeEventListener("focusin", enter);
      el.removeEventListener("focusout", leave);
    };
  }, []);
  const wasPickable = useRef(pickable);
  useLayoutEffect(() => {
    const lost = wasPickable.current && !pickable && inside.current;
    wasPickable.current = pickable;
    if (lost && (!document.activeElement || document.activeElement === document.body)) (statusRef.current ?? headingRef.current)?.focus();
  }, [pickable]);
  const marks = (o: DecisionCardOption) => (
    <>
      {o.id === recommended && <Badge id={`${id}-r`} className="decision-option-recommended">{t("decisionCard.recommended")}</Badge>}
      {!open && o.id === answer && (
        <span className="decision-option-chosen">
          <Icon of={doneIcon} size={16} />
          {t("decisionCard.chosen")}
        </span>
      )}
    </>
  );
  return (
    <DecisionShell ref={card} state={state} heading={heading} headingId={`${id}-h`} headingRef={headingRef} context={context}
      badge={state !== "open" && <Badge tone={TONE[state]}>{t(`decisionCard.state_${state}`)}</Badge>}>
      <p id={`${id}-q`} className="decision-card-question">{question}</p>
      {pickable ? (
        <fieldset aria-labelledby={`${id}-q`} className="decision-card-options">
          {options.map((o) => {
            const busy = sending === o.id;
            const held = !!sending && !busy;
            return (
              // One row: the button names the option (label and the mark, short), the detail sits beside it as its description.
              // The button's ::after covers the row, so the whole row presses (stretched target, KIN-500).
              <div key={o.id} className="decision-option decision-option-live">
                <span className="decision-option-ring" aria-hidden="true">{busy && <Spinner size="sm" />}</span>
                <BareButton className="decision-option-pick" aria-busy={busy || undefined} aria-disabled={held || busy || undefined}
                  aria-describedby={o.detail ? `${id}-d-${o.id}` : undefined}
                  onClick={() => {
                    if (!sending) onAnswer(o.id);
                  }}>
                  <span className="decision-option-label">{o.label}</span>
                  {o.id === recommended && <>{" "}{marks(o)}</>}
                </BareButton>
                {o.detail && <p id={`${id}-d-${o.id}`} className="decision-option-detail">{o.detail}</p>}
              </div>
            );
          })}
        </fieldset>
      ) : (
        <ul className="decision-card-options plain-list">
          {options.map((o) => (
            <li key={o.id} className="decision-option decision-option-read" aria-labelledby={`${id}-l-${o.id}`}
              data-chosen={!open && o.id === answer ? "" : undefined}>
              <span className="decision-option-text">
                <span id={`${id}-l-${o.id}`} className="decision-option-label">{o.label}</span>
                {o.detail && <span className="decision-option-detail">{o.detail}</span>}
              </span>
              {marks(o)}
            </li>
          ))}
        </ul>
      )}
      {!open && answerText && (
        <div className="decision-card-words">
          <span className="decision-card-words-label">{t("decisionCard.ownWords")}</span>
          <p className="decision-card-words-text">{answerText}</p>
        </div>
      )}
      {unsent && (
        <div className="decision-card-words">
          <span className="decision-card-words-label">{t("decisionCard.unsent")}</span>
          <p className="decision-card-words-text">{words}</p>
        </div>
      )}
      {wordsNotice}
      {pickable && onAnswerText && (
        <form className="decision-card-words-form" onSubmit={(e) => {
          e.preventDefault();
          const text = words.trim();
          if (text && !sending) onAnswerText(text);
        }}>
          <Field label={t("decisionCard.wordsLabel")} hint={t("decisionCard.wordsHint")} measure="full">
            {(c) => (
              <TextArea {...c} rows={3} value={words} maxLength={textLimit} aria-disabled={!!sending || undefined}
                onChange={(e) => setWords(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
                    e.preventDefault();
                    e.currentTarget.form?.requestSubmit();
                  }
                }} />
            )}
          </Field>
          <div className="actions">
            <Button type="submit" variant="secondary" loading={sending === WORDS} loadingText={t("decisionCard.sending")}
              disabled={!words.trim() || (!!sending && sending !== WORDS)}>
              {t("decisionCard.send")}
            </Button>
            {/* KIN-656: the person may leave the choice to the agent, in words it reads as the answer. */}
            <Button variant="ghost" aria-disabled={!!sending || undefined} onClick={() => {
              if (!sending) onAnswerText(t("decisionCard.delegateAnswer"));
            }}>
              {t("decisionCard.delegate")}
            </Button>
          </div>
        </form>
      )}
      <output className="visually-hidden">{sending ? t("decisionCard.sendingAnnounce") : ""}</output>
      {status && <div ref={statusRef} tabIndex={-1} className="decision-card-status">{status}</div>}
      {error}
    </DecisionShell>
  );
}
