import { useEffect, useId, useLayoutEffect, useRef, type ReactNode, type RefObject } from "react";
import { createPortal } from "react-dom";
import { leave } from "./motion/motion";
import { NoticeRegion } from "./notify";

export interface DialogProps {
  title: string;
  /** Escape, the browser's own close, and what the content's buttons call. The owner then stops rendering the dialog. */
  onClose: () => void;
  children: ReactNode;
  /** "alertdialog" for a question that must be answered (ConfirmDialog); `describedBy` is the id of its text. */
  role?: "dialog" | "alertdialog";
  describedBy?: string;
  /** sm 420 px (a question), md 640 px (a form; the default), lg 960 px (a preview). On a phone each is a bottom sheet. */
  size?: "sm" | "md" | "lg";
  /**
   * Where the focus starts: an element, or "control" for the first field or button; the title by default, so a screen
   * reader begins there.
   */
  initialFocus?: RefObject<HTMLElement | null> | "control";
  /** Gets the focus back instead of what had it before the dialog opened. */
  returnFocus?: HTMLElement | null;
  /** Beside the title, at the start and at the end of its line. */
  icon?: ReactNode;
  headerEnd?: ReactNode;
  /** The buttons, the main one last; they stay in view while the content scrolls. */
  footer?: ReactNode;
  /** Opens and closes without motion: what confirms who the user is (step-up). */
  still?: boolean;
  /** onClose only asks (unsaved input): when the browser closes the dialog by itself, it opens again behind the question. */
  stays?: boolean;
}

/** Where a closed dialog gave the focus back to. */
const openers = new WeakMap<Element, HTMLElement | null>();

/** The opener, or, when it went away with the dialog it was in, that dialog's own opener (a form with a question on it). */
function backTo(opener: HTMLElement | null): HTMLElement | null {
  const dialog = opener?.isConnected === false && opener.closest("dialog");
  return dialog ? backTo(openers.get(dialog) ?? null) : opener;
}

/**
 * The one modal (KIN-270): a native <dialog> opened with showModal, so the browser keeps the page behind it inert and
 * the focus inside. Escape closes; the focus returns to where it was. On a phone it is a sheet at the bottom edge.
 * It carries the density of the section it was opened from (KIN-489). Messages (ui/notify) show and are announced inside it, as the page's status region is inert.
 */
export function Dialog({ title, onClose, children, role = "dialog", describedBy, size = "md", initialFocus, returnFocus, icon, headerEnd, footer, still, stays }: DialogProps) {
  const id = useId();
  const ref = useRef<HTMLDialogElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  // The dialog opens once: a new onClose each render (inline callbacks) must not move the focus out of a field.
  const latest = useRef({ onClose, initialFocus, returnFocus, still, stays });
  useEffect(() => {
    latest.current = { onClose, initialFocus, returnFocus, still, stays };
  });

  // Layout effects, as their cleanup runs while the dialog is still in the page: close() lets go of the inert page
  // before the focus goes back to it.
  useLayoutEffect(() => {
    const dialog = ref.current!;
    const opener = document.activeElement as HTMLElement | null;
    const start = latest.current.initialFocus;
    // KIN-489: the portal leaves the section that sets the density (data-density), so the dialog takes it from where it
    // was opened. The tokens gate it to mouse-and-keyboard desktops; touch and the Mini App keep 44 px. Copied once, at
    // open: sections hard-code "compact" today, so it does not change while the dialog is up.
    // A dialog opened by a route (?new=1) has no opener: then the page's own section.
    const section = opener?.closest<HTMLElement>("[data-density]") ?? document.querySelector<HTMLElement>("[data-density]");
    const density = section?.dataset.density;
    if (density) dialog.dataset.density = density;
    dialog.showModal();
    const first = start === "control" ? dialog.querySelector<HTMLElement>("input:enabled, button:enabled") : start?.current;
    (first ?? heading.current)?.focus();

    const onCancel = (e: Event) => {
      if (e.target !== dialog) return; // a file field inside: its picker was cancelled
      e.preventDefault(); // the owner closes it
      latest.current.onClose();
    };
    // The browser may close it without asking (Chrome: a second Escape in a row).
    const onNativeClose = (e: Event) => {
      if (e.target !== dialog || dialog.open) return;
      if (latest.current.stays) {
        dialog.showModal();
        heading.current?.focus();
      }
      latest.current.onClose();
    };
    dialog.addEventListener("cancel", onCancel);
    dialog.addEventListener("close", onNativeClose);
    // KIN-573: says when the body has more below its edge, for the foot to show it. Content may arrive or grow later.
    const body = dialog.querySelector<HTMLElement>(".dialog-body")!;
    const mark = () => dialog.toggleAttribute("data-more", body.scrollHeight - body.clientHeight - body.scrollTop > 1);
    const sizes = new ResizeObserver(mark);
    const watch = () => {
      for (const el of [body, ...body.children]) sizes.observe(el);
      mark();
    };
    const content = new MutationObserver(watch);
    content.observe(body, { childList: true, subtree: true });
    body.addEventListener("scroll", mark, { passive: true });
    watch();
    return () => {
      sizes.disconnect();
      content.disconnect();
      body.removeEventListener("scroll", mark);
      dialog.removeEventListener("cancel", onCancel);
      dialog.removeEventListener("close", onNativeClose);
      if (!latest.current.still) leave(dialog);
      dialog.close();
      const back = backTo(latest.current.returnFocus ?? opener);
      openers.set(dialog, back);
      // The opener may be gone (an empty state that got its first row): then the page's heading.
      (back?.isConnected ? back : document.querySelector<HTMLElement>(".page-heading"))?.focus();
    };
  }, []);

  return createPortal(
    <dialog ref={ref} role={role} aria-labelledby={`${id}-title`} aria-describedby={describedBy} className={`dialog dialog-${size}`} data-still={still || undefined}>
      <div className="dialog-head">
        {icon}
        <h2 id={`${id}-title`} ref={heading} tabIndex={-1}>
          {title}
        </h2>
        {headerEnd}
      </div>
      <div className="dialog-body">{children}</div>
      {footer && <div className="dialog-actions">{footer}</div>}
      <NoticeRegion />
    </dialog>,
    document.body,
  );
}
