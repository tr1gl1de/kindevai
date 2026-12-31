import { useEffect, useId, useLayoutEffect, useRef, useState, type ClipboardEvent, type DragEvent, type KeyboardEvent, type ReactNode, type Ref } from "react";
import { useTranslation } from "react-i18next";
import { Button, buttonClass, IconButton } from "./Button";
import { Icon } from "./Icon";
import { attachmentIcon, moveUpIcon, stopIcon } from "./icons";
import { Input, TextArea } from "./Input";
import { SETTLE_MS } from "./settle";
import { useMediaQuery } from "./useMediaQuery";

/**
 * Sets a text field's height to its text's, borders included (the box is border-box, forms.css). What holds
 * the field keeps its height meanwhile: a list above would grow for a moment, and the browser would move it off its end.
 */
function fit(el: HTMLTextAreaElement | null) {
  if (!el) return;
  const holder = el.parentElement;
  if (holder) holder.style.minHeight = `${holder.offsetHeight}px`;
  el.style.height = "auto";
  el.style.height = `${el.scrollHeight + Math.max(0, el.offsetHeight - el.clientHeight)}px`;
  if (holder) holder.style.minHeight = "";
}

/** The share of the screen the composer may rise by: a keyboard never takes more. */
const MAX_INSET = 0.5;

/**
 * How far the on-screen keyboard covers the bottom of the page, in CSS px. Nothing while the page is pinch-zoomed: the
 * visual viewport is then smaller because of the zoom, not of a keyboard.
 */
function keyboardInset(viewport: VisualViewport): number {
  if ((viewport.scale ?? 1) > 1.01) return 0;
  const inset = window.innerHeight - viewport.height - viewport.offsetTop;
  return Math.round(Math.min(Math.max(0, inset), window.innerHeight * MAX_INSET));
}

/** A line of a clipboard's text that only points at a file: an address or a path, never a sentence. */
const pointsAtFile = (line: string, names: ReadonlySet<string>) =>
  /^(https?|file|blob|data):\S+$/i.test(line) || names.has(line) || names.has(line.slice(Math.max(line.lastIndexOf("/"), line.lastIndexOf("\\")) + 1));

/**
 * The files a paste brings, or none when its text is what was meant. A screenshot is a file alone. "Copy image" in a
 * browser and a file copied in a file manager put the picture's address or the file's name beside it as text: the file
 * is meant, and that text is not pasted. Excel and Word put a picture of the copied text beside it (with rich text, or
 * HTML that has words): there the text is what was meant, and the browser pastes it.
 */
export function pastedFiles(data: DataTransfer | null): File[] {
  const files = [...(data?.files ?? [])];
  if (!data || !files.length) return [];
  const text = data.getData("text/plain").trim();
  if (!text) return files;
  if ([...(data.types ?? [])].includes("text/rtf")) return [];
  const html = data.getData("text/html");
  if (html && new DOMParser().parseFromString(html, "text/html").body.textContent?.trim()) return [];
  const names = new Set(files.map((f) => f.name));
  return text.split(/\r?\n/).every((line) => pointsAtFile(line.trim(), names)) ? files : [];
}

/**
 * How Enter behaves here, named by the line that says it: a new line on a touch screen and in the Telegram Mini App
 * (features/telegram/webapp.ts marks the root), else send. A touch screen has no known hardware keyboard, so its line
 * names no shortcut; the Mini App on a computer has one.
 */
function useEnterKeys(): "chat.keys" | "chat.keysTouch" | "chat.keysMiniApp" {
  const coarse = useMediaQuery("(pointer: coarse)");
  if (coarse) return "chat.keysTouch";
  return document.documentElement.dataset.tg === undefined ? "chat.keys" : "chat.keysMiniApp";
}

/** Files offered to the screen, which checks its limits and lists them (`children`, above the text). */
export interface ComposerAttachments {
  onFiles: (files: File[]) => void;
  children?: ReactNode;
  /** What may be attached (types, sizes): describes the Attach button. */
  hint?: ReactNode;
}

/**
 * What the screen offers for the words being typed (the commands of a chat after "/"): a list above the text that the
 * arrows walk while the focus stays in the field.
 */
export interface ComposerSuggest {
  /** The list is shown now. */
  open: boolean;
  /** The id of the listbox inside `list`, and of the option the arrows stand on. */
  id: string;
  activeId?: string;
  /** Drawn above the text: the listbox while it is open, and whatever announces it. */
  list: ReactNode;
  /** A key pressed in the field. True: the list took it (an arrow, Enter on an option, Escape), so the field does not. */
  onKeyDown: (e: KeyboardEvent<HTMLTextAreaElement>) => boolean;
}

/**
 * Where the person writes to the agent (KIN-429), as in Claude and Cursor. The text grows with what is typed up to the
 * height the stylesheet allows, then scrolls. With a mouse Enter sends and Shift+Enter starts a new line; where a finger
 * types (KIN-577: a coarse pointer, the Mini App) there is no Shift, so Enter starts a line and the button sends.
 * Ctrl/Cmd+Enter sends everywhere (a hardware keyboard on a tablet), and a word still being composed by an input method is
 * never sent. The line under the text says which of the two it is, so no screen says it itself: read with the field, and in
 * sight in a wide composer while the field has the focus or is empty (KIN-435). While the answer streams, Stop takes Send's place and the draft is kept.
 * `attachments` (off unless given): files by paste, by drop, or by the button that does the same (WCAG 2.5.7).
 * `suggest` (off unless given): the screen's list of what the typed words may become. The field is its combobox in all but
 * the role, which a multi-line field cannot have: it names the list (aria-controls) and the option the arrows stand on
 * (aria-activedescendant), and gives the list every key first, so Enter on an option does not send.
 * On a phone it stays above the on-screen keyboard: the visual viewport's lower edge is kept in `--keyboard-inset`, a
 * bottom margin, so the screen's chat column (the list above it scrolls) gives up that room. The screen gives the column
 * the height of the view; the composer is never pinned over the conversation.
 * The label is read by a screen reader only: the composer stands alone under the conversation it continues, as in every
 * chat; so every composer gives a `placeholder` that says what to write (KIN-463: a visible cue that the label alone,
 * hidden, does not give). The `counter` is a separate element from the `hint`, with a gap, in tabular figures.
 * The look (owner, 18.12.2026): one rounded card — the text on top, a row of actions under it (Attach, an icon with a name, then the
 * screen's own `actions`, a named group), and Send, a square key with the composer's concentric corner, at the row's end. Send and Stop are icon buttons named by
 * their words (the accessible name and a pointer user's tooltip), as in every chat.
 */
export function Composer({ label, value, onChange, onSend, onStop, streaming, placeholder, hint, counter, near, over: overLimit, attachments, suggest, actions, sendEmpty, quiet, sending, effect, sendLabel, sendIcon, ref }: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  /** The text without the spaces around it; never empty unless `sendEmpty`. The screen clears `value` when it has taken it. */
  onSend: (text: string) => void;
  onStop?: () => void;
  streaming?: boolean;
  placeholder?: string;
  /** One short sentence under the text, on one line: what the agent can see, what it cannot do. It takes the keys' line. */
  hint?: ReactNode;
  /** The length against its limit ("12 / 4000"), its own element beside the hint; `over`: the limit is passed. */
  counter?: string;
  /** The text is close to its limit: said once by a screen reader, when it gets there. */
  near?: boolean;
  over?: boolean;
  attachments?: ComposerAttachments;
  suggest?: ComposerSuggest;
  /** The screen's own pill actions beside Attach (small buttons with the class `composer-pill`). */
  actions?: ReactNode;
  /** An empty text is sent too (`onSend("")`): the screen sends files without words or says what is missing. */
  sendEmpty?: boolean;
  /** Send is a plain button: the page's one main button is its next step or decision (KIN-277), not the chat. */
  quiet?: boolean;
  /** A message is on its way: Send waits (busy, "Sending…") and takes nothing more; the text stays editable. */
  sending?: boolean;
  /**
   * The head of the composer, where a message can be several things: the choice of what it is (KIN-422) and what limits it.
   * What it will do then is the `hint`, beside Send.
   */
  effect?: ReactNode;
  /** Send says what it does ("Ask"): a key with words instead of the arrow alone. */
  sendLabel?: string;
  /** Only the arrow is drawn and `sendLabel` names it: the choice at the head has the word already. */
  sendIcon?: boolean;
  /** The text field, for a screen that puts a question back to edit it (MessageActions onEdit). */
  ref?: Ref<HTMLTextAreaElement>;
}) {
  const { t } = useTranslation();
  const id = useId();
  const area = useRef<HTMLTextAreaElement | null>(null);
  const frame = useRef<HTMLFormElement>(null);
  const keys = useEnterKeys();
  const touch = keys !== "chat.keys";
  const [over, setOver] = useState(false);

  // On every change of the text, the screen's too (cleared after sending, a question put back to edit).
  useLayoutEffect(() => {
    fit(area.current);
    // oxlint-disable-next-line react/exhaustive-effect-dependencies -- `value` is what changes the height
  }, [value]);

  // A narrower column wraps the same text into more lines: measure again when the width changes (not the height we set).
  useEffect(() => {
    const el = area.current;
    if (!el) return;
    let width = -1;
    const observer = new ResizeObserver(([entry]) => {
      const now = entry?.contentRect.width ?? -1;
      if (now === width) return;
      width = now;
      fit(el);
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  useEffect(() => {
    const viewport = window.visualViewport;
    const el = frame.current;
    if (!viewport || !el) return;
    const place = () => el.style.setProperty("--keyboard-inset", `${keyboardInset(viewport)}px`);
    // Resize and scroll come in bursts while the keyboard slides: one update a frame.
    let pending = 0;
    const later = () => {
      if (!pending) pending = requestAnimationFrame(() => {
        pending = 0;
        place();
      });
    };
    place();
    viewport.addEventListener("resize", later);
    viewport.addEventListener("scroll", later);
    return () => {
      cancelAnimationFrame(pending);
      viewport.removeEventListener("resize", later);
      viewport.removeEventListener("scroll", later);
    };
  }, []);

  // Stop takes the place of Send by itself: a press that was on its way to Send must not end the answer.
  const stops = !!streaming && !!onStop;
  const stopped = useRef({ shown: stops, at: Number.NEGATIVE_INFINITY });
  useLayoutEffect(() => {
    if (stops !== stopped.current.shown) stopped.current = { shown: stops, at: performance.now() };
  }, [stops]);
  const stop = () => {
    if (performance.now() - stopped.current.at >= SETTLE_MS) onStop?.();
  };

  const send = () => {
    if (streaming || sending) return;
    const text = value.trim();
    if (text || sendEmpty) onSend(text);
    else area.current?.focus();
  };
  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (suggest?.onKeyDown(e)) {
      e.preventDefault();
      e.stopPropagation(); // Escape closes the list, not the panel the chat stands in
      return;
    }
    // 229: the key went to an input method (Safari reports no isComposing for the Enter that ends a word).
    if (e.key !== "Enter" || e.nativeEvent.isComposing || e.keyCode === 229) return;
    if (!(e.ctrlKey || e.metaKey) && (e.shiftKey || touch)) return; // a new line
    e.preventDefault();
    send();
  };
  const onPaste = (e: ClipboardEvent<HTMLTextAreaElement>) => {
    const files = attachments ? pastedFiles(e.clipboardData) : [];
    if (!files.length) return;
    e.preventDefault();
    attachments!.onFiles(files);
  };
  const dragging = (e: DragEvent) => !!attachments && [...(e.dataTransfer?.types ?? [])].includes("Files");
  const onDrop = (e: DragEvent<HTMLFormElement>) => {
    setOver(false);
    if (!dragging(e)) return;
    e.preventDefault();
    const files = [...e.dataTransfer.files];
    if (files.length) attachments!.onFiles(files);
  };

  return (
    // oxlint-disable-next-line jsx-a11y/no-noninteractive-element-interactions -- the drop zone; the Attach button does the same (WCAG 2.5.7)
    <form
      ref={frame}
      className={over ? "composer drag-over" : "composer"}
      onSubmit={(e) => {
        e.preventDefault();
        send();
      }}
      onDragOver={(e) => {
        if (!dragging(e)) return;
        e.preventDefault();
        setOver(true);
      }}
      onDragLeave={(e) => {
        // Moving onto the composer's own parts is not leaving it.
        if (e.relatedTarget instanceof Node && e.currentTarget.contains(e.relatedTarget)) return;
        setOver(false);
      }}
      onDrop={onDrop}
      // A tap on the composer's own buttons keeps the field's focus: a blur would close the keyboard and bring the tab
      // bar back under the finger before the tap arrives.
      onMouseDown={(e) => {
        if (touch && e.target !== area.current && document.activeElement === area.current) e.preventDefault();
      }}
    >
      <label htmlFor={id} className="visually-hidden">{label}</label>
      {effect && <div id={`${id}-effect`} className="composer-effect">{effect}</div>}
      {attachments?.children}
      {suggest?.list}
      <TextArea
        id={id}
        ref={(el) => {
          area.current = el;
          if (typeof ref === "function") ref(el);
          else if (ref) ref.current = el;
        }}
        className="composer-text"
        rows={1}
        value={value}
        placeholder={placeholder}
        enterKeyHint={touch ? "enter" : "send"}
        aria-autocomplete={suggest ? "list" : undefined}
        aria-controls={suggest?.open ? suggest.id : undefined}
        aria-activedescendant={suggest?.open ? suggest.activeId : undefined}
        aria-describedby={[effect && `${id}-effect`, counter && `${id}-counter`, `${id}-hint`].filter(Boolean).join(" ")}
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={onKeyDown}
        onPaste={onPaste}
      />
      <div className="row composer-bar">
        {(attachments || actions) && (
          // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- buttons beside the text, not form fields: a named group (APG)
          <div role="group" aria-label={t("chat.composerActions")} className="actions composer-actions">
            {attachments && (
              <>
                <Input id={`${id}-files`} type="file" multiple className="visually-hidden composer-files"
                  aria-describedby={attachments.hint ? `${id}-files-hint` : undefined}
                  onChange={(e) => {
                    const files = e.target.files ? [...e.target.files] : [];
                    e.target.value = ""; // the same file can be chosen again
                    if (files.length) attachments.onFiles(files);
                  }} />
                <label htmlFor={`${id}-files`} title={t("chat.attach")} className={buttonClass("ghost", "md", "icon-button composer-attach")}>
                  <span className="button-icon" aria-hidden="true"><Icon of={attachmentIcon} /></span>
                  <span className="visually-hidden">{t("chat.attach")}</span>
                </label>
                {attachments.hint && <span id={`${id}-files-hint`} className="visually-hidden">{attachments.hint}</span>}
              </>
            )}
            {actions}
          </div>
        )}
        {hint ? (
          // One line, one thing: beside a hint how Enter behaves is only read out with the field.
          <span id={`${id}-hint`} className={`composer-hint ${sendLabel ? "composer-does" : "muted"}`} title={!sendLabel && typeof hint === "string" ? hint : undefined}>
            <span className="visually-hidden">{t(keys)}</span> {hint}
          </span>
        ) : (
          <span id={`${id}-hint`} className="composer-hint composer-keys muted">{t(keys)}</span>
        )}
        {counter && (
          <span id={`${id}-counter`} className={overLimit ? "composer-counter over" : "composer-counter"}>
            {counter}
            {overLimit && <span className="visually-hidden"> {t("chat.overLimit")}</span>}
          </span>
        )}
        {/* Polite, and only when the state flips (the text changes then), not on every keystroke. Mounted before there is
            anything to say, or a screen reader may not say it. */}
        {(counter || near !== undefined) && (
          <output className="visually-hidden">{overLimit ? t("chat.overLimit") : near ? t("chat.nearLimit") : ""}</output>
        )}
        {streaming && onStop ? (
          <IconButton variant="secondary" className="composer-send" label={t("chat.stop")} icon={<Icon of={stopIcon} />} onClick={stop} />
        ) : streaming ? null : sendLabel && !sendIcon ? (
          <Button type="submit" variant={quiet ? "secondary" : "primary"} className="composer-send composer-send-words" loading={sending} loadingText={t("chat.sending")}>
            {sendLabel}
          </Button>
        ) : (
          <IconButton type="submit" variant={quiet ? "secondary" : "primary"} className="composer-send" icon={<Icon of={moveUpIcon} />}
            label={sending ? t("chat.sending") : (sendLabel ?? t("chat.send"))} loading={sending} />
        )}
      </div>
    </form>
  );
}
