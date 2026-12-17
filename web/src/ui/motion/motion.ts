/** The motion tokens of styles/tokens.css, for what scripts start (motion.test.tsx keeps them equal). */
export const DURATION = { fast: 120, base: 180, slow: 240 };
export const EASE = { enter: "cubic-bezier(0, 0, 0.2, 1)", move: "cubic-bezier(0.2, 0, 0, 1)" };

/** Where an element comes from. Only what the compositor moves: nothing is laid out again (RFC KIN-A-35, section 6). */
export interface Start {
  opacity?: 0;
  transform?: string;
}

export const reducedMotion = () => typeof window.matchMedia === "function" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;

/**
 * Brings an element from `start` to its place. Asked for each time, as the styles' reduced-motion rule does not reach
 * the Web Animations API; without that API, and in a tab nobody looks at, the change shows at once.
 */
export function play(el: HTMLElement, start: Start, duration: number, easing = EASE.enter) {
  if (document.hidden || reducedMotion() || typeof el.animate !== "function") return;
  el.animate([{ ...start }, { ...(start.opacity === 0 && { opacity: 1 }), ...(start.transform && { transform: "none" }) }], { duration, easing });
}

/**
 * Lets a dialog React has just removed fade out (styles/dialog.css, [data-leaving]). Call it from the cleanup of a layout
 * effect: the owner, the page and the focus are free at once, what fades is only a picture: inert, unknown to
 * assistive technology, in the top layer where it was.
 */
export function leave(dialog: HTMLDialogElement) {
  // A frame put back into the page would load its document again.
  if (reducedMotion() || typeof dialog.showPopover !== "function" || dialog.querySelector("iframe")) return;
  const { scrollTop } = dialog;
  const body = dialog.querySelector<HTMLElement>(".dialog-body");
  const bodyTop = body?.scrollTop ?? 0;
  queueMicrotask(() => {
    if (dialog.isConnected) return; // StrictMode ran the effect twice: it is still open
    dialog.setAttribute("inert", "");
    dialog.setAttribute("aria-hidden", "true");
    dialog.removeAttribute("role"); // the shell looks for an open [role="dialog"] before it takes Escape
    dialog.dataset.leaving = "";
    dialog.setAttribute("popover", "manual");
    document.body.append(dialog);
    const gone = () => dialog.remove();
    try {
      dialog.showPopover();
    } catch {
      return gone();
    }
    dialog.scrollTop = scrollTop;
    if (body) body.scrollTop = bodyTop; // the body scrolls, not the dialog (KIN-491)
    void Promise.allSettled(dialog.getAnimations().map((a) => a.finished)).then(gone);
    // Animations stand still in a tab nobody looks at, and what was typed into the dialog must not stay in the page.
    setTimeout(gone, 2 * DURATION.base);
  });
}
