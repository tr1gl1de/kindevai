import { useEffect, useRef, useState, useSyncExternalStore, type RefObject } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import { Button } from "../../ui/Button";
import { CopyButton } from "../../ui/CopyButton";
import { Icon } from "../../ui/Icon";
import { noNetworkIcon, warningIcon } from "../../ui/icons";
import type { ChatMessage } from "../../ui/MessageList";
import { Spinner } from "../../ui/Spinner";
import { holdClosing } from "../telegram/webapp";
import { looksSecret } from "./secret";
import { takeLeft } from "./textDrafts";
import { leftAt, NotKept, OneAtATime, sendAnyway, sendOrWait, takeBack, unsentOf, watchUnsent, type Sending, type Unsent } from "./unsent";
import type { ChatDraft } from "./useDraft";
import "./request.css";

/**
 * KIN-581: how a chat sends the words of its field (`draft`, of the same `place`). Without a network the message waits as a
 * line of the list (`line`); `status` says so to a screen reader and stands beside the field.
 * `say` words a refusal the way the chat does; `onBack` hears that a message returned to the field.
 */
export function useUnsent(place: string, draft: ChatDraft, box: RefObject<HTMLTextAreaElement | null>, say: (e: unknown) => string, onBack?: (m: Unsent) => void) {
  const { t } = useTranslation();
  const waiting = useSyncExternalStore(watchUnsent, () => unsentOf(place));
  const [out, setOut] = useState(false);
  const busy = useRef(false); // set before React shows it: a second Enter sends nothing more

  const left = useRef(draft);
  useEffect(() => {
    left.current = draft;
  });
  // What waited when the page went away is words in the field again; only the person sends it.
  useEffect(() => {
    if (!place || unsentOf(place)) return;
    const m = takeLeft(leftAt(place), !left.current.text.trim());
    if (m?.text) left.current.putBack(m, true);
  }, [place]);
  const waits = !!waiting;
  useEffect(() => (waits ? holdClosing() : undefined), [waits]);

  // A message in the field after a try without an answer: the server may have it. Said until the field is empty or sends.
  const [doubt, setDoubt] = useState("");
  if (doubt && (doubt !== place || !draft.text.trim())) setDoubt("");

  /**
   * Sends `text` (`sent`: with what else makes it this message, its files). Resolves to true when the server has it, false
   * when it waits, undefined when an earlier send is still out; rejects with what `say` words, or with NotKept (`onlyNow`):
   * then the words stay in the field, with their key.
   */
  const send = async (text: string, how: { post: (requestKey: string, signal: AbortSignal) => Promise<unknown>; mark?: Sending["mark"]; onlyNow?: boolean }, { sent = text, files, as }: { sent?: string; files?: Unsent["files"]; as?: Unsent["as"] } = {}) => {
    if (busy.current) return undefined;
    busy.current = true;
    setOut(true);
    setDoubt("");
    try {
      const requestKey = unsentOf(place) ? "" : draft.requestKey(sent);
      const done = await sendOrWait(place, { text, sent, requestKey, files, as }, { post: (signal) => how.post(requestKey, signal), mark: how.mark, onlyNow: how.onlyNow });
      if (done) draft.delivered(text); // words typed meanwhile stay
      else draft.handOver(text);
      return done;
    } catch (e) {
      if (e instanceof NotKept && e.tried) setDoubt(place); // its words are still in the field
      throw e;
    } finally {
      busy.current = false;
      setOut(false);
    }
  };

  const cancel = () => {
    const m = takeBack(place);
    if (!m) return;
    setDoubt(m.tried ? place : "");
    draft.putBack(m);
    onBack?.(m);
    box.current?.focus();
  };
  const line = useUnsentLine(place, say, cancel, box);
  const why = whyHeld(t, waiting, say);
  const state = waiting?.state === "waiting" ? t("request.unsentWaiting") : why;
  const told = !waiting ? doubt && t("request.unsentDoubt")
    : state && mayHaveArrived(waiting) ? `${state.replace(/\.$/, "")}. ${t("request.unsentTried")}` : state;
  return {
    send,
    /** A send is out, or its fate is being found out. */
    sending: out,
    waiting,
    line,
    /** Takes the message that waits back into the field. */
    cancel,
    status: (
      <>
        <output className="visually-hidden">{told}</output>
        {doubt && !waiting && <p className="small muted">{t("request.unsentDoubt")}</p>}
      </>
    ),
    /** What to say of a send that was rejected. */
    say: (e: unknown) => (e instanceof OneAtATime ? t("request.unsentFirst") : say(e)),
  };
}

type Kind = NonNullable<Unsent["as"]>;

/**
 * The message that waits, as a line of the list: for a screen whose list is drawn apart from its field, `onBack` takes it
 * back into the field. `now`: what a message of this chat can be at the moment (nothing: the person may not write), where that changes.
 */
export function useUnsentLine(place: string, say: (e: unknown) => string, onBack: () => void, box: RefObject<HTMLTextAreaElement | null>, now?: readonly Kind[]): ChatMessage | undefined {
  const { t } = useTranslation();
  const m = useSyncExternalStore(watchUnsent, () => unsentOf(place));
  if (!m) return undefined;
  const files = (m.files ?? []).map((f) => f.name).join(", ");
  return {
    id: "unsent",
    author: "user",
    text: m.text,
    pending: true,
    // It goes as what it was written as, or not at all (KIN-435).
    meta: m.as && <span>{t(`taskFeed.as_${m.as}`)}</span>,
    under: (
      <>
        {files && <p className="small muted">{files}</p>}
        <UnsentState m={m} why={whyHeld(t, m, say, now)} over={isOver(m, now)} mute={now?.length === 0} onCancel={onBack} onSend={() => void sendAnyway(place)} box={box} />
      </>
    ),
  };
}

/** What it was written as is over: the server will refuse it however often it is sent (KIN-435). */
const isOver = (m: Unsent, now?: readonly Kind[]) => m.state === "held"
  && ((typeof m.why === "object" && isApiError(m.why.error, "talk_moved")) || (!!m.as && !!now && !now.includes(m.as)));

function whyHeld(t: TFunction, m: Unsent | undefined, say: (e: unknown) => string, now?: readonly Kind[]): string {
  if (!m?.why) return "";
  if (now?.length === 0) return t("taskFeed.movedNone");
  if (isOver(m, now)) return m.as ? t("request.unsentOver", { as: t(`taskFeed.becomes_${m.as}`) }) : t("request.unsent_moved");
  return typeof m.why === "object" ? t("request.unsentError", { error: say(m.why.error) }) : t(`request.unsent_${m.why}`);
}

/** An earlier try may have arrived, its answer lost. `moved` has looked for it in the chat: it did not. */
const mayHaveArrived = (m: Unsent) => m.tried && m.why !== "moved";

function UnsentState({ m, why, over, mute, onCancel, onSend, box }: { m: Unsent; why: string; over: boolean; mute: boolean; onCancel: () => void; onSend: () => void; box: RefObject<HTMLTextAreaElement | null> }) {
  const { t } = useTranslation();
  // The buttons go as the message goes: whoever had the focus on one is taken to the field.
  const [handOn] = useState(() => (el: HTMLElement | null) => () => {
    if (el?.contains(document.activeElement)) box.current?.focus();
  });
  if (m.state === "sending") return <div className="unsent small muted"><Spinner size="sm" /> {t("chat.sending")}</div>;
  return (
    <div className="unsent small">
      <p className="muted">
        <Icon of={m.state === "held" ? warningIcon : noNetworkIcon} size={16} />
        {m.state === "held" ? why : t("request.unsentWaiting")}
      </p>
      {mayHaveArrived(m) && <p className="muted">{t("request.unsentTried")}</p>}
      {looksSecret(m.text) && <p className="muted">{t("request.draftSecret")}</p>}
      <div className="actions">
        {mute ? <CopyButton size="sm" text={m.text} failedHint={t("chat.copyFailed")} /> // no field to put it into
          : over ? <Button ref={handOn} size="sm" onClick={onCancel}>{t("request.unsentBack")}</Button>
          : (
            <>
              {m.state === "held" && <Button ref={handOn} size="sm" onClick={onSend}>{t("request.unsentSend")}</Button>}
              <Button ref={handOn} size="sm" variant="ghost" onClick={onCancel}>{t("request.unsentCancel")}</Button>
            </>
          )}
      </div>
    </div>
  );
}
