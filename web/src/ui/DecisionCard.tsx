import { useEffect, useId, useLayoutEffect, useRef, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Badge, type Tone } from "./Badge";
import { BareButton } from "./Button";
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
  /** The last line: until when it waits, who answered and when, why it closed. */
  status?: ReactNode;
  /** What went wrong with an answer (feedback FormAlert). */
  error?: ReactNode;
}

const TONE: Record<DecisionCardState, Tone> = { open: "warning", answered: "success", expired: "neutral", cancelled: "neutral" };

/**
 * A question the agent asks the person while it works (KIN-481), as a card in the chat: the stamp and the heading, the
 * question in the agent's words, the options as a ballot of full-width rows, then what became of it.
 * Nothing is chosen in advance and no option looks like the primary one, a confirmation of something destructive
 * included: the recommended option carries the word "Recommended" in its name (WCAG 1.4.1), not the emphasis.
 * The options are a group named by the question; each is one button with its detail as the description. While an answer
 * is sent the others are `aria-disabled` (they keep the focus, ux.md). A closed request lists the options as text with
 * the chosen one marked in words. Every text of the agent is text, never markup.
 */
export function DecisionCard({ heading, context, question, options, recommended, state, answer, canAnswer, sending, onAnswer, status, error }: DecisionCardProps) {
  const { t } = useTranslation();
  const id = useId();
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
    <section ref={card} className="decision-card" data-state={state} aria-labelledby={`${id}-h`}>
      <header className="decision-card-head">
        <span className="decision-card-stamp" aria-hidden="true">
          <Icon of={decisionsIcon} size={20} />
        </span>
        <span className="decision-card-title">
          <span id={`${id}-h`} ref={headingRef} tabIndex={-1} className="decision-card-heading">{heading}</span>
          {context && <span className="decision-card-context">{context}</span>}
        </span>
        {!open && <Badge tone={TONE[state]}>{t(`decisionCard.state_${state}`)}</Badge>}
      </header>
      <p id={`${id}-q`} className="decision-card-question">{question}</p>
      {pickable ? (
        <fieldset aria-labelledby={`${id}-q`} className="decision-card-options">
          {options.map((o) => {
            const busy = sending === o.id;
            const held = !!sending && !busy;
            return (
              <BareButton key={o.id} className="decision-option" aria-busy={busy || undefined} aria-disabled={held || busy || undefined}
                // The name is all the visible text, in reading order: label, detail, mark "Recommended" (WCAG 2.5.3, KIN-500).
                aria-labelledby={[`${id}-l-${o.id}`, o.detail && `${id}-d-${o.id}`, o.id === recommended && `${id}-r`].filter(Boolean).join(" ")}
                onClick={() => {
                  if (!sending) onAnswer(o.id);
                }}>
                <span className="decision-option-ring" aria-hidden="true">{busy && <Spinner size="sm" />}</span>
                <span className="decision-option-text">
                  <span id={`${id}-l-${o.id}`} className="decision-option-label">{o.label}</span>
                  {/* A space between the words: the visible text then reads as the name does (axe label-content-name-mismatch). */}
                  {o.detail && <>{" "}<span id={`${id}-d-${o.id}`} className="decision-option-detail">{o.detail}</span></>}
                </span>{" "}
                {marks(o)}
              </BareButton>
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
      {status && <div ref={statusRef} tabIndex={-1} className="decision-card-status">{status}</div>}
      {error}
    </section>
  );
}
