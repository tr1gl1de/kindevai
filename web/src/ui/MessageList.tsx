import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { IconButton } from "./Button";
import { Icon } from "./Icon";
import { moveDownIcon } from "./icons";
import { Markdown } from "./Markdown";
import { Tooltip } from "./Tooltip";

/** One message of a chat with the agent. */
export interface ChatMessage {
  id: string;
  /** `notice`: what happened in the chat, not said by anyone (a new plan revision, a merge conflict) — full width. */
  author: "user" | "agent" | "notice";
  /** Who wrote it, when not the reader or the agent ("A colleague"); also what a screen reader names the message. */
  authorName?: string;
  /** The person's words as typed; the agent's as Markdown (untrusted: ui/Markdown keeps it safe). Copied and read out. */
  text: string;
  /** Shown instead of `text`: words a screen made of it (code left out), a notice's card. */
  body?: ReactNode;
  /** One quiet line above the words: who exactly, when, about what, its state. */
  meta?: ReactNode;
  /** Under the words: the files the message carries, what became of it (read by the agent). */
  under?: ReactNode;
  /** The answer is still being written: its text grows. */
  streaming?: boolean;
  /** Folded thinking and steps over the answer (ui/ActivityFold). */
  activity?: ReactNode;
  /** What went wrong with this message, with what to do (ux.md, errors). */
  error?: ReactNode;
  /** Under the message (ui/MessageActions). */
  actions?: ReactNode;
}

/** Closer to the end than this, the list follows what is added. */
const NEAR_PX = 48;
/** How much of a finished answer is read out: its first sentence, at most this long; the rest is in the list. */
const READ_CHARS = 100;
/** The status is emptied this long before it speaks, so the same words are read again (a retried answer). */
const SAY_MS = 100;
/** After the list first shows messages, layout changes within this time still count as opening. */
const SETTLE_MS = 600;

/** Scrolls a list to its newest message. */
function end(el: HTMLElement | null) {
  if (el) el.scrollTop = el.scrollHeight;
}

/**
 * A list that opens at its end may cut an older message through at the top (its words and file row half hidden). Then it
 * opens at the top of that message instead, when the message fits the list; "Jump to latest" is offered, as after any
 * scroll up. A message taller than the list is left as it is: no position shows it whole.
 */
function openOnWholeMessage(list: HTMLElement | null, content: HTMLElement | null): boolean {
  if (!list || !content) return false;
  const top = list.getBoundingClientRect().top;
  for (const message of Array.from(content.children)) {
    const box = message.getBoundingClientRect();
    if (box.bottom <= top) continue; // above the view: not cut, just earlier
    if (box.top >= top - 1 || box.height > list.clientHeight) return false;
    list.scrollTop += box.top - top - 8; // 8: the list's top padding
    return true;
  }
  return false;
}

/** The words of an answer without Markdown's marks, for the screen reader's announcement. */
function plain(text: string): string {
  const words = text.replace(/```[^\n]*\n?/g, " ").replace(/[*_`~#>|]/g, "").replace(/\[([^\]]*)\]\([^)]*\)/g, "$1").replace(/\s+/g, " ").trim();
  const sentence = /^.+?[.!?](?=\s|$)/.exec(words)?.[0];
  if (sentence && sentence.length <= READ_CHARS) return sentence;
  return words.length > READ_CHARS ? `${words.slice(0, READ_CHARS).trimEnd()}…` : words;
}

/**
 * A conversation with the agent (KIN-429), as in Claude and Cursor: the person's messages on the right, the agent's as
 * plain full-width text without a card. It keeps the newest message in view while the reader is at the end, and stays
 * where the reader scrolled to otherwise, offering "Jump to latest"; sending always goes to the end.
 * Accessibility (APG, WCAG 4.1.3): a `log` that a keyboard can scroll; it is not read out by itself (aria-live off), as
 * every streamed word would be: a polite status says once that the agent answers and then reads the finished answer's
 * first sentence (a retry is announced again, the same words included).
 * The focus never moves unless the person presses "Jump to latest", which leaves it on the list.
 * The height comes from the screen: the list fills its column and scrolls inside it.
 */
export function MessageList({ label, messages }: { label: string; messages: ChatMessage[] }) {
  const { t } = useTranslation();
  const id = useId();
  const log = useRef<HTMLDivElement>(null);
  const content = useRef<HTMLDivElement>(null);
  const following = useRef(true);
  const [away, setAway] = useState(false);
  const [said, setSaid] = useState("");
  const seen = useRef<Map<string, boolean> | null>(null);
  const sayLater = useRef<number>(undefined);
  useEffect(() => () => window.clearTimeout(sayLater.current), []);
  const known = useRef<Set<string> | null>(null);
  const started = useRef(false);
  const settle = useRef(false);
  const settling = useRef<number>(undefined);
  useEffect(() => () => window.clearTimeout(settling.current), []);
  // Keeps the end in view; while the list settles (fonts, folds and Markdown still change heights) an older message
  // cut through at the top takes the top of the list instead, and the reader is then "away" from the end.
  const follow = useCallback(() => {
    if (!following.current) return;
    end(log.current);
    if (settle.current && openOnWholeMessage(log.current, content.current)) {
      following.current = false;
      setAway(true);
    }
  }, []);

  const toEnd = () => end(log.current);

  // After each change and before it is painted: the person's own new message takes the list to the end; otherwise the
  // list follows only a reader who is there.
  useLayoutEffect(() => {
    const before = known.current;
    known.current = new Set(messages.map((m) => m.id));
    // The person's message may come together with the start of the answer to it.
    if (before && messages.some((m) => m.author === "user" && !before.has(m.id))) {
      following.current = true;
      setAway(false);
    }
    if (messages.length > 0 && !started.current) {
      started.current = true; // the first messages the list shows, however late they come: it settles for a moment
      settle.current = true;
      settling.current = window.setTimeout(() => (settle.current = false), SETTLE_MS);
    }
    follow();
  }, [messages, follow]);

  // A streamed answer, a code block or a fold that opens grows the list without a new message.
  useEffect(() => {
    const el = content.current;
    if (!el) return;
    const observer = new ResizeObserver(follow);
    observer.observe(el);
    return () => observer.disconnect();
  }, [follow]);

  useEffect(() => {
    const before = seen.current;
    const now = new Map(messages.filter((m) => m.author === "agent").map((m) => [m.id, !!m.streaming] as const));
    seen.current = now;
    if (!before) return; // what was there when the list opened is not news
    const say = (text: string) => {
      setSaid("");
      window.clearTimeout(sayLater.current);
      sayLater.current = window.setTimeout(() => setSaid(text), SAY_MS);
    };
    for (const m of messages) {
      if (m.author !== "agent") continue;
      const was = before.get(m.id);
      // A retried answer streams again under its own id.
      if (m.streaming && was !== true) say(t("chat.answering"));
      else if (!m.streaming && was !== false) say(t("chat.answered", { text: plain(m.text) }));
    }
  }, [messages, t]);

  return (
    <div className="message-list-frame">
      <div
        ref={log}
        role="log"
        aria-label={label}
        aria-live="off"
        // oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- a region that scrolls must take the keyboard (WCAG 2.1.1, axe scrollable-region-focusable)
        tabIndex={0}
        className="message-list"
        onScroll={({ currentTarget: el }) => {
          following.current = el.scrollHeight - el.scrollTop - el.clientHeight < NEAR_PX;
          setAway(!following.current);
        }}
      >
        <div ref={content} className="message-list-content">
          {messages.map((m) => (
            <Message key={m.id} message={m} authorId={`${id}-${m.id}`} />
          ))}
        </div>
      </div>
      {away && (
        <div className="message-list-jump">
          <Tooltip text={t("chat.jumpToLatest")}>
            <IconButton
              label={t("chat.jumpToLatest")}
              title={undefined}
              variant="secondary"
              icon={<Icon of={moveDownIcon} />}
              onClick={() => {
                following.current = true;
                toEnd();
                setAway(false);
                log.current?.focus({ preventScroll: true });
              }}
            />
          </Tooltip>
        </div>
      )}
      <output className="visually-hidden">{said}</output>
    </div>
  );
}

function Message({ message: m, authorId }: { message: ChatMessage; authorId: string }) {
  const { t } = useTranslation();
  const user = m.author === "user";
  const name = m.authorName ?? (user ? t("chat.you") : m.author === "notice" ? t("chat.notice") : t("chat.agent"));
  return (
    <article className={`message message-${m.author}`} aria-labelledby={authorId} aria-busy={m.streaming || undefined}>
      <span id={authorId} className="visually-hidden">{name}</span>
      {m.meta && <div className="message-meta muted small">{m.meta}</div>}
      {m.activity}
      {m.author === "notice" ? (
        m.body ?? <p>{m.text}</p>
      ) : user ? (
        // Files sent without words: no empty bubble, the files stand alone.
        (m.body ?? m.text) ? <div className="message-bubble">{m.body ?? m.text}</div> : null
      ) : (
        <div className="message-answer">
          {m.body ?? <Markdown text={m.text} streaming={m.streaming} />}
          {m.streaming && <span className="message-caret" aria-hidden="true" />}
        </div>
      )}
      {m.under}
      {m.error && <div className="message-error">{m.error}</div>}
      {m.actions}
    </article>
  );
}
