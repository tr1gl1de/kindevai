import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { BareButton, IconButton } from "./Button";
import { Icon, type IconNode } from "./Icon";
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
  /** The person's message that has not gone yet. */
  pending?: boolean;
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

/** Scrolls a list to its newest message. */
function end(el: HTMLElement | null) {
  if (el) el.scrollTop = el.scrollHeight;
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
  const [scrolled, setScrolled] = useState(false); // something lies above the top edge: it fades (no layout read)
  const [said, setSaid] = useState("");
  const seen = useRef<Map<string, boolean> | null>(null);
  const sayLater = useRef<number>(undefined);
  useEffect(() => () => window.clearTimeout(sayLater.current), []);
  const known = useRef<Set<string> | null>(null);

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
    if (following.current) end(log.current);
  }, [messages]);

  // A streamed answer, a code block or a fold that opens grows the list without a new message; a tab bar or a keyboard
  // that comes takes room from its box.
  useEffect(() => {
    const el = content.current;
    if (!el) return;
    const observer = new ResizeObserver(() => {
      if (following.current) end(log.current);
    });
    observer.observe(el);
    if (log.current) observer.observe(log.current);
    return () => observer.disconnect();
  }, []);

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
      {/* oxlint-disable-next-line jsx-a11y/no-noninteractive-element-interactions -- the handler only keeps a focused child clear of the jump button; it adds no interaction of its own */}
      <div
        ref={log}
        role="log"
        aria-label={label}
        aria-live="off"
        // oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- a region that scrolls must take the keyboard (WCAG 2.1.1, axe scrollable-region-focusable)
        tabIndex={0}
        className="message-list"
        data-scrolled={scrolled || undefined}
        // KIN-502: scroll-padding only counts when the browser scrolls at all; a control that is already inside the list's
        // box (a message action near its bottom edge) gets no scroll and may stay under the floating jump button.
        onFocus={({ currentTarget: list, target }) => {
          const jump = list.parentElement?.querySelector(".message-list-jump");
          // A mouse click never moves the list; only keyboard focus does.
          if (!jump || target === list || !(target instanceof Element) || !target.matches(":focus-visible")) return;
          const item = target.getBoundingClientRect();
          const b = jump.getBoundingClientRect();
          const top = list.getBoundingClientRect().top;
          // A target taller than the free area above the button cannot clear it: leave it to the browser.
          if (item.height > b.top - top) return;
          if (item.left < b.right && item.right > b.left && item.bottom > b.top && item.top < b.bottom) {
            // Never more than brings its top to the list's top edge: its ring stays visible.
            list.scrollBy({ top: Math.min(item.bottom - b.top + 1, item.top - top) });
            // At the very end the jump button goes away now, not when the scroll event arrives.
            following.current = list.scrollHeight - list.scrollTop - list.clientHeight < NEAR_PX;
            setAway(!following.current);
          }
        }}
        onScroll={({ currentTarget: el }) => {
          following.current = el.scrollHeight - el.scrollTop - el.clientHeight < NEAR_PX;
          setAway(!following.current);
          setScrolled(el.scrollTop > 0);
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
    <article className={`message message-${m.author}`} aria-labelledby={authorId} aria-busy={m.streaming || undefined} data-pending={m.pending || undefined}>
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

/** A question the empty chat offers to start with: a title, the words it puts into the composer, an icon. */
export interface ChatSuggestion {
  id: string;
  title: string;
  text: string;
  icon: IconNode;
}

/**
 * What an empty chat shows (owner, 18.12.2026): a greeting with one line on what the agent can do, and short cards of
 * questions to start with. A card only puts its words into the composer (`onPick`): the person reads, edits and sends
 * them; nothing is sent by the card itself.
 */
export function ChatWelcome({ title, text, suggestions, suggestionsLabel, onPick }: {
  title?: string;
  text: string;
  suggestions?: ChatSuggestion[];
  suggestionsLabel?: string;
  onPick?: (text: string) => void;
}) {
  return (
    <div className="chat-welcome">
      {title && <p className="chat-welcome-title">{title}</p>}
      <p className="muted chat-welcome-text">{text}</p>
      {onPick && suggestions && suggestions.length > 0 && (
        <ul className="plain-list chat-suggestions" aria-label={suggestionsLabel}>
          {suggestions.map((x) => (
            <li key={x.id}>
              <BareButton className="chat-suggestion" onClick={() => onPick(x.text)}>
                <span className="chat-suggestion-icon" aria-hidden="true"><Icon of={x.icon} /></span>
                <span className="chat-suggestion-title">{x.title}</span>
                <span className="chat-suggestion-text muted">{x.text}</span>
              </BareButton>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
