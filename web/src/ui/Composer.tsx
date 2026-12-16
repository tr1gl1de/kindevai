import { useEffect, useId, useLayoutEffect, useRef, useState, type ClipboardEvent, type DragEvent, type KeyboardEvent, type ReactNode, type Ref } from "react";
import { useTranslation } from "react-i18next";
import { Button, buttonClass } from "./Button";
import { Icon } from "./Icon";
import { attachmentIcon, stopIcon, submitIcon } from "./icons";
import { Input, TextArea } from "./Input";

/** Files offered to the screen, which checks its limits and lists them (`children`, above the text). */
export interface ComposerAttachments {
  onFiles: (files: File[]) => void;
  children?: ReactNode;
}

/**
 * Where the person writes to the agent (KIN-429), as in Claude and Cursor. The text grows with what is typed up to the
 * height the stylesheet allows, then scrolls. Enter sends, Shift+Enter starts a new line, and a word still being composed
 * by an input method is never sent. While the answer streams, Stop takes Send's place and the draft is kept.
 * `attachments` (off unless given): files by paste, by drop, or by the button that does the same (WCAG 2.5.7).
 * On a phone it stays above the on-screen keyboard: the visual viewport's lower edge is kept in `--keyboard-inset`.
 * The label is read by a screen reader only: the composer stands alone under the conversation it continues, as in every
 * chat; `placeholder` may show an example.
 */
export function Composer({ label, value, onChange, onSend, onStop, streaming, placeholder, hint, attachments, ref }: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  /** The text without the spaces around it; never empty. The screen clears `value` when it has taken it. */
  onSend: (text: string) => void;
  onStop?: () => void;
  streaming?: boolean;
  placeholder?: string;
  /** One short sentence under the text: what the agent can see, what it cannot do. */
  hint?: ReactNode;
  attachments?: ComposerAttachments;
  /** The text field, for a screen that puts a question back to edit it (MessageActions onEdit). */
  ref?: Ref<HTMLTextAreaElement>;
}) {
  const { t } = useTranslation();
  const id = useId();
  const area = useRef<HTMLTextAreaElement | null>(null);
  const frame = useRef<HTMLFormElement>(null);
  const [over, setOver] = useState(false);

  // On every change of the text, the screen's too (cleared after sending, a question put back to edit).
  useLayoutEffect(() => {
    const el = area.current;
    if (!el) return;
    el.style.height = "auto";
    // The borders too: the box is border-box (forms.css).
    el.style.height = `${el.scrollHeight + Math.max(0, el.offsetHeight - el.clientHeight)}px`;
    // oxlint-disable-next-line react/exhaustive-effect-dependencies -- `value` is what changes the height
  }, [value]);

  useEffect(() => {
    const viewport = window.visualViewport;
    const el = frame.current;
    if (!viewport || !el) return;
    const place = () => {
      const inset = Math.max(0, Math.round(window.innerHeight - viewport.height - viewport.offsetTop));
      el.style.setProperty("--keyboard-inset", `${inset}px`);
    };
    place();
    viewport.addEventListener("resize", place);
    viewport.addEventListener("scroll", place);
    return () => {
      viewport.removeEventListener("resize", place);
      viewport.removeEventListener("scroll", place);
    };
  }, []);

  const send = () => {
    if (streaming) return;
    const text = value.trim();
    if (text) onSend(text);
    else area.current?.focus();
  };
  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    // 229: the key went to an input method (Safari reports no isComposing for the Enter that ends a word).
    if (e.key !== "Enter" || e.shiftKey || e.nativeEvent.isComposing || e.keyCode === 229) return;
    e.preventDefault();
    send();
  };
  const onPaste = (e: ClipboardEvent<HTMLTextAreaElement>) => {
    const files = attachments ? [...(e.clipboardData?.files ?? [])] : [];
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
      onDragLeave={() => setOver(false)}
      onDrop={onDrop}
    >
      <label htmlFor={id} className="visually-hidden">{label}</label>
      {attachments?.children}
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
        enterKeyHint="send"
        aria-describedby={hint ? `${id}-hint` : undefined}
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={onKeyDown}
        onPaste={onPaste}
      />
      <div className="row composer-bar">
        {attachments && (
          <>
            <Input id={`${id}-files`} type="file" multiple className="visually-hidden composer-files"
              onChange={(e) => {
                const files = e.target.files ? [...e.target.files] : [];
                e.target.value = ""; // the same file can be chosen again
                if (files.length) attachments.onFiles(files);
              }} />
            <label htmlFor={`${id}-files`} className={buttonClass("ghost", "sm", "composer-attach")}>
              <span className="button-icon" aria-hidden="true"><Icon of={attachmentIcon} /></span>
              {t("chat.attach")}
            </label>
          </>
        )}
        {hint && <span id={`${id}-hint`} className="composer-hint muted">{hint}</span>}
        {streaming && onStop ? (
          <Button className="composer-send" icon={<Icon of={stopIcon} />} onClick={onStop}>{t("chat.stop")}</Button>
        ) : !streaming && (
          <Button type="submit" variant="primary" className="composer-send" icon={<Icon of={submitIcon} />}>{t("chat.send")}</Button>
        )}
      </div>
    </form>
  );
}
