import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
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
  /** Another person's message: it comes in like an answer and does not take the reader to the end. */
  other?: boolean;
  /** For a line nobody asked for (a notice, a colleague's message): the words that tell of it when it comes. */
  say?: string;
  /** Said before this list was opened, though it came into it later (a history that was read late): not news. */
  old?: boolean;
  /** It stays at the end whatever comes (a part that could not be read, what waits for the person). */
  tail?: boolean;
  /** The person's message that has not gone yet. */
  pending?: boolean;
  /** The answer is still being written: its text grows. */
  streaming?: boolean;
  /** Words of what a streaming line is doing ("waiting for a machine"): announced, and again when they change. */
  status?: string;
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

/** The words of an answer without Markdown's marks, for the screen reader's announcement. */
function plain(text: string): string {
  const words = text.replace(/```[^\n]*\n?/g, " ").replace(/[*_`~#>|]/g, "").replace(/\[([^\]]*)\]\([^)]*\)/g, "$1").replace(/\s+/g, " ").trim();
  const sentence = /^.+?[.!?](?=\s|$)/.exec(words)?.[0];
  if (sentence && sentence.length <= READ_CHARS) return sentence;
  return words.length > READ_CHARS ? `${words.slice(0, READ_CHARS).trimEnd()}…` : words;
}

/**
 * The lines that are new: not known, and not above everything known (older ones that were loaded). One that comes in
 * between, before what still runs or waits at the end, is news like one at the end; `old` ones are history wherever they stand.
 */
function newLines(messages: ChatMessage[], known: ReadonlySet<string>): ChatMessage[] {
  // What stays at the end (an answer being written, a message that waits) says nothing of what came above it.
  const first = messages.findIndex((m) => known.has(m.id) && !m.streaming && !m.pending && !m.tail);
  return messages.slice(first + 1).filter((m) => !known.has(m.id) && !m.old);
}

/**
 * A conversation with the agent (KIN-429), as in Claude and Cursor: the person's messages on the right, the agent's as
 * plain full-width text without a card. It keeps the newest message in view while the reader is at the end, and stays
 * where the reader scrolled to otherwise, offering "Jump to latest"; sending always goes to the end.
 * Accessibility (APG, WCAG 4.1.3): a `log` that a keyboard can scroll; it is not read out by itself (aria-live off), as
 * every streamed word would be: a polite status says once that the agent answers and then reads the finished answer's
 * first sentence (a retry is announced again, the same words included).
 * Everything that came with one read is said together, once: lines that were loaded above the known ones are not news.
 * The focus never moves unless the person presses "Jump to latest", which leaves it on the list.
 * The height comes from the screen: the list fills its column and scrolls inside it. `before` stands above the first
 * message (a button that loads older ones): what is loaded there leaves the line being read where it is.
 */
export function MessageList({ label, messages, before: above }: { label: string; messages: ChatMessage[]; before?: ReactNode }) {
  const { t } = useTranslation();
  const id = useId();
  const log = useRef<HTMLDivElement>(null);
  const content = useRef<HTMLDivElement>(null);
  const following = useRef(true);
  // Of the box, as last seen: at a scroll, or when the list placed itself. It gets taller without a scroll, and a
  // reader's first scroll after a change of height is theirs (KIN-632).
  const height = useRef<number | null>(null);
  const [away, setAway] = useState(false);
  const [scrolled, setScrolled] = useState(false); // something lies above the top edge: it fades (no layout read)
  const [said, setSaid] = useState("");
  const seen = useRef<{ ids: Set<string>; live: Map<string, boolean | string> } | null>(null);
  const sayLater = useRef<number>(undefined);
  useEffect(() => () => window.clearTimeout(sayLater.current), []);
  const known = useRef<{ ids: Set<string>; pending: boolean } | null>(null);

  const put = useRef<number>(undefined); // where the list has just put itself: the browser tells of that scroll later
  const toEnd = useCallback(() => {
    const el = log.current;
    if (!el) return;
    const was = el.scrollTop;
    el.scrollTop = el.scrollHeight;
    if (el.scrollTop !== was) put.current = el.scrollTop;
  }, []);

  // The first message in view and how far down the content it stands: whatever grows above it, the reader's line does not
  // move. Not measured from the box: a scroll the browser has not told of yet (Home, a wheel) would be taken back. The
  // browser's own anchoring is off (chat.css): Safari has none, and two would correct each other.
  const anchor = useRef<{ el: Element; top: number } | null>(null);
  const holdPlace = useCallback(() => {
    const el = log.current;
    const lines = content.current?.getElementsByClassName("message");
    if (!el || !lines) return;
    const edge = el.getBoundingClientRect().top;
    let from = 0;
    let to = lines.length; // the first line whose bottom is under the upper edge
    while (from < to) {
      const mid = (from + to) >> 1;
      if (lines[mid]!.getBoundingClientRect().bottom > edge) to = mid;
      else from = mid + 1;
    }
    const first = lines[from];
    anchor.current = first ? { el: first, top: first.getBoundingClientRect().top - content.current!.getBoundingClientRect().top } : null;
  }, []);
  const box = useRef<number | null>(null); // the height of the box, at the last placing
  const place = useCallback(() => {
    const el = log.current;
    if (!el) return;
    const lost = (box.current ?? el.clientHeight) - el.clientHeight;
    box.current = el.clientHeight;
    if (el.clientHeight) height.current = el.clientHeight; // 0: a list that is not shown
    // KIN-631 (WCAG 2.4.11): what the keyboard is on in a message stays in view, whatever else moves the list.
    const active = document.activeElement;
    const focused = active !== el && el.contains(active) && active!.matches(":focus-visible") ? active!.getBoundingClientRect() : null;
    const edge = el.getBoundingClientRect();
    if (following.current) {
      // Going on to the end would carry it over the upper edge: a small step of an answer being written, or the whole way
      // back when the keyboard has gone up to it and the browser has not told of that scroll yet.
      const toGo = el.scrollHeight - el.scrollTop - el.clientHeight;
      const whole = focused && focused.top >= edge.top - 1 && focused.bottom <= edge.bottom + Math.max(lost, 0) + 1;
      if (toGo < 1 || !whole || focused.top - toGo >= edge.top) return toEnd();
      following.current = false;
      setAway(true);
      holdPlace();
    }
    // The box lost room at its lower edge (the row of "Jump to latest", a phone's keyboard) and what stood there with it.
    const under = focused ? focused.bottom - edge.bottom : 0;
    if (lost > 0 && under > 0 && under <= lost + 1) { // clientHeight is rounded
      el.scrollTop += under;
      holdPlace();
      return;
    }
    const a = anchor.current;
    if (!a?.el.isConnected || !content.current) return;
    const moved = a.el.getBoundingClientRect().top - content.current.getBoundingClientRect().top - a.top;
    if (Math.abs(moved) < 1) return;
    a.top += moved; // counted once, though the browser tells of this scroll later
    el.scrollTop += moved;
  }, [toEnd, holdPlace]);

  // After each change and before it is painted: the person's own new message takes the list to the end; otherwise the
  // list follows only a reader who is there.
  useLayoutEffect(() => {
    const before = known.current;
    known.current = { ids: new Set(messages.map((m) => m.id)), pending: messages.some((m) => m.pending) };
    // The person's message may come together with the start of the answer to it. Older ones loaded above are not new,
    // nor is one that waited in the list and has now gone: the reader may be elsewhere by then.
    if (before && !before.pending && newLines(messages, before.ids).some((m) => m.author === "user" && !m.other)) {
      following.current = true;
      setAway(false);
      return toEnd();
    }
    place();
  }, [messages, place, toEnd]);

  // The row of "Jump to latest" takes its room together with the list's answer to it, not a frame before.
  useLayoutEffect(place, [away, place]);

  // A streamed answer, a code block or a fold that opens grows the list without a new message; a tab bar or a keyboard
  // that comes takes room from its box.
  useEffect(() => {
    const el = content.current;
    if (!el) return;
    const observer = new ResizeObserver(place);
    observer.observe(el);
    if (log.current) observer.observe(log.current);
    return () => observer.disconnect();
  }, [place]);

  useEffect(() => {
    const before = seen.current;
    seen.current = {
      ids: new Set(messages.map((m) => m.id)),
      live: new Map(messages.filter((m) => m.author === "agent").map((m) => [m.id, m.streaming ? (m.status ?? true) : false] as const)),
    };
    if (!before) return; // what was there when the list opened is not news
    const say = (text: string) => {
      setSaid("");
      window.clearTimeout(sayLater.current);
      sayLater.current = window.setTimeout(() => setSaid(text), SAY_MS);
    };
    const news = new Set(newLines(messages, before.ids));
    const words: string[] = [];
    for (const m of messages) {
      const was = before.live.get(m.id);
      if (m.author !== "agent" || m.say) {
        if (m.say && news.has(m)) words.push(m.say);
      } // A retried answer streams again under its own id.
      else if (m.streaming && was !== (m.status ?? true)) words.push(m.status ?? t("chat.answering"));
      else if (!m.streaming && was !== false && (was !== undefined || news.has(m))) words.push(t("chat.answered", { text: plain(m.text) }));
    }
    if (words.length > 0) say(words.join(" "));
  }, [messages, t]);

  return (
    <div className="message-list-frame" data-away={away || undefined}>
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
        onScroll={({ currentTarget: el }) => {
          setScrolled(el.scrollTop > 0);
          // A box that changed its height was not scrolled by the reader: the observer places the list again.
          const resized = height.current !== null && height.current !== el.clientHeight;
          height.current = el.clientHeight;
          // Nor was the list's own: by the time the browser tells of it the content may have grown.
          const own = el.scrollTop === put.current;
          put.current = undefined;
          if ((resized || own) && following.current) return;
          following.current = el.scrollHeight - el.scrollTop - el.clientHeight < NEAR_PX;
          setAway(!following.current);
          holdPlace();
        }}
      >
        <div ref={content} className="message-list-content">
          {above}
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
