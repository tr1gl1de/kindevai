import * as Toast from "@radix-ui/react-toast";
import { useEffect, useLayoutEffect, useRef, useState, type FocusEvent } from "react";
import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";
import { ACTION_MS, VISIBLE_MS, place, type Notice } from "./noticeRules";
import { Icon } from "./Icon";
import { noNetworkIcon } from "./icons";
import { dismissStale, retryStale, type OldBecause } from "./stale";

/** What the browser would have done with an Escape that nobody handled: ask the topmost modal dialog to close. */
function closeTopDialog() {
  const top = [...document.querySelectorAll<HTMLDialogElement>("dialog[open]")].at(-1);
  if (!top) return;
  if (typeof top.requestClose === "function") top.requestClose();
  else if (top.dispatchEvent(new Event("cancel", { cancelable: true }))) top.close();
}

/**
 * The notices of one place, on Radix Toast (MIT). Loaded apart from the app's first visit (the bundle budget): the
 * region mounts at once and this follows. Radix announces through <body> unless told where, and the page is inert while
 * a modal <dialog> is open, so the announcer container is the region itself (KIN-447).
 */
export default function NoticeToasts({ shown, pinned, line, announcer, remove }: {
  shown: Notice[];
  pinned?: OldBecause;
  /** Where the pinned one stands apart from the others (NoticeLine). */
  line?: HTMLElement | null;
  announcer: HTMLElement;
  remove: (id: number) => void;
}) {
  const { t } = useTranslation();
  const ref = useRef<HTMLOListElement>(null);
  const cameFrom = useRef<Element | null>(null);
  const [hovered, setHovered] = useState(false);
  const count = shown.length + (pinned && !line ? 1 : 0);
  // Placed before they are painted, and again when the focus or the page moves under them.
  useLayoutEffect(() => {
    const el = ref.current;
    if (!count || !el) return;
    const update = () => place(el);
    // Clicks go through a notice (KIN-268), so it gets no pointer events of its own: the pointer is found here.
    const onMove = (e: PointerEvent) => {
      const r = el.getBoundingClientRect();
      setHovered(e.pointerType !== "touch" && e.clientX >= r.left && e.clientX <= r.right && e.clientY >= r.top && e.clientY <= r.bottom);
    };
    update();
    // KIN-581: the pinned one stays while screens change under it: a page that loaded, a tab bar that came back as the
    // focus left a field (after the event, hence the frame).
    let frame = 0;
    const later = () => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(update);
    };
    const page = new ResizeObserver(later);
    page.observe(document.body);
    document.addEventListener("focusout", later);
    document.addEventListener("pointermove", onMove);
    document.addEventListener("focusin", update);
    document.addEventListener("scroll", update, { passive: true, capture: true });
    window.addEventListener("resize", update); // a phone's keyboard opening
    return () => {
      cancelAnimationFrame(frame);
      page.disconnect();
      document.removeEventListener("focusout", later);
      document.removeEventListener("pointermove", onMove);
      window.removeEventListener("resize", update);
      document.removeEventListener("focusin", update);
      document.removeEventListener("scroll", update, { capture: true });
      setHovered(false);
    };
  }, [count]);

  // Radix pauses on the pointer over its viewport's wrapper (and on focus inside it itself); that never gets one here.
  // Not on mount: nothing was hovered yet, and a leave without an enter is noise.
  const first = useRef(true);
  useEffect(() => {
    if (first.current) {
      first.current = false;
      return;
    }
    ref.current?.parentElement?.dispatchEvent(new Event(hovered ? "pointermove" : "pointerleave"));
  }, [hovered]);

  const onFocus = (e: FocusEvent) => {
    if (!ref.current?.contains(e.relatedTarget)) cameFrom.current = e.relatedTarget;
  };
  const act = (n: Notice) => {
    const back = cameFrom.current?.isConnected ? cameFrom.current : document.querySelector(".page-heading");
    if (ref.current?.contains(document.activeElement)) (back as HTMLElement | null)?.focus();
    remove(n.id);
    n.action?.run();
  };
  return (
    <Toast.Provider label={t("ui.notices")} swipeDirection="right" duration={VISIBLE_MS} announcerContainer={announcer}>
      {shown.map((n) => (
        <NoticeItem key={n.id} notice={n} onAction={() => act(n)} onFocus={onFocus} onGone={remove} />
      ))}
      <Toast.Viewport ref={ref} className="notices" aria-atomic="false" label={t("ui.notices")}>
        {pinned && !line && <PinnedItem why={pinned} />}
      </Toast.Viewport>
      {pinned && line && createPortal(<PinnedItem why={pinned} line />, line)}
    </Toast.Provider>
  );
}

/** Whether the notice of this episode has been said: each dialog shows it again, none says it again. */
let told = false;

/** Refresh was pressed and the answer is "no network": the button goes with the focus on it, and Dismiss takes it. */
const handFocusOn = (el: HTMLButtonElement) => () => {
  if (el === document.activeElement) el.parentElement?.querySelector<HTMLElement>(".notice-close")?.focus();
};

/** KIN-574: the pinned one. No Radix toast: it has no timer, and its Escape would be the page's for as long as it stays. */
function PinnedItem({ why, line = false }: { why: Exclude<OldBecause, false>; line?: boolean }) {
  const { t } = useTranslation();
  const message = t(`app.${why}`);
  const item = useRef<HTMLElement>(null);
  // Written into the status region once it is on the page: a region that arrives with its text is not always read.
  const said = useRef<HTMLOutputElement>(null);
  const [again] = useState(() => told);
  useEffect(() => {
    told = true;
    said.current!.textContent = message;
  }, [message]);
  useLayoutEffect(() => {
    const el = item.current!;
    const dialog = el.closest("dialog");
    // Radix takes Tab between its own toasts and would pass over these buttons: here the browser's order holds.
    const tab = (e: KeyboardEvent) => e.key === "Tab" && e.stopPropagation();
    el.addEventListener("keydown", tab);
    return () => {
      el.removeEventListener("keydown", tab);
      // Gone with the focus on its button: to the dialog it was in (the page behind is inert), else the page's heading.
      if (el.contains(document.activeElement)) {
        if (dialog) dialog.tabIndex = -1;
        (dialog ?? document.querySelector<HTMLElement>(".page-heading"))?.focus();
      }
      // The episode is over when no dialog or page shows it a moment later.
      setTimeout(() => (told = !!document.querySelector(".notice-close")));
    };
  }, []);
  // A click leaves the focus where the person was typing.
  const keep = (e: { preventDefault: () => void }) => e.preventDefault();
  const parts = (
    <>
      {line && why === "offline" && <Icon of={noNetworkIcon} size={16} />}
      <output ref={said} className="notice-text" aria-live={again ? "off" : undefined} />
      {/* Offline there is nothing to press: the connection is watched, and the notice goes with its return. */}
      {why === "stale" && (
        <button ref={handFocusOn} type="button" className="notice-action" onMouseDown={keep} onClick={retryStale}>
          {t("app.refresh")}
        </button>
      )}
      <button type="button" className="notice-action notice-close" aria-label={t("app.dismiss")} onMouseDown={keep} onClick={dismissStale}>
        ×
      </button>
    </>
  );
  return line
    ? <section ref={item} className="notice" aria-label={t("app.state")}>{parts}</section>
    : <li ref={(el) => void (item.current = el)} className="notice">{parts}</li>;
}

function NoticeItem({ notice, onAction, onFocus, onGone }: {
  notice: Notice;
  onAction: () => void;
  onFocus: (e: FocusEvent) => void;
  onGone: (id: number) => void;
}) {
  const { id, message, action } = notice;
  const [leaving, setLeaving] = useState(false);
  const ref = useRef<HTMLLIElement>(null);
  useEffect(() => {
    if (!leaving) return;
    // It fades out with its message still in it (KIN-161) and goes when that animation ends: one clock, the browser's.
    // With reduced motion (or no animation API) there is none, so it goes at once.
    const running = ref.current?.getAnimations?.() ?? [];
    let gone = false;
    const done = () => {
      if (!gone) onGone(id);
    };
    if (!running.length) done();
    else void Promise.allSettled(running.map((a) => a.finished)).then(done);
    return () => {
      gone = true;
    };
  }, [leaving, id, onGone]);
  return (
    // Polite ("background"): only the new message is read, without interrupting the user. Without an action there is
    // nothing to do in it, so it is no Tab stop (and the focus in it would hold it on screen). Escape closes it only
    // from inside the viewport: elsewhere it closes a dialog or a popover, and the notice announced there stays.
    <Toast.Root
      ref={ref}
      className="notice"
      type="background"
      tabIndex={action ? 0 : -1}
      duration={action ? ACTION_MS : VISIBLE_MS}
      open={!leaving}
      onOpenChange={(open) => !open && setLeaving(true)}
      onEscapeKeyDown={(e) => {
        if (ref.current?.parentElement?.contains(document.activeElement)) return;
        e.preventDefault(); // Radix then leaves the notice alone ...
        closeTopDialog(); // ... and, as a handled Escape no longer reaches the browser, the dialog is closed here
      }}
    >
      <Toast.Description className="notice-text">{message}</Toast.Description>
      {action && (
        <Toast.Action altText={action.label} asChild>
          <button type="button" className="notice-action" onClick={onAction} onFocus={onFocus}>
            {action.label}
          </button>
        </Toast.Action>
      )}
    </Toast.Root>
  );
}
