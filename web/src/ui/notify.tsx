import { createContext, useCallback, useContext, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";

const NotifyContext = createContext<(message: string) => void>(() => {});

const VISIBLE_MS = 6000;
/** --motion-slow: the toast fades out with its message still in it, then the message is cleared (KIN-161). */
const LEAVE_MS = 240;

/**
 * How much of what the user needs next lies under the toast: the focused control weighs most, then every button a form
 * or a dialog ends with.
 */
function covered(toast: Element): number {
  const t = toast.getBoundingClientRect();
  const under = (el: Element) => {
    const r = el.getBoundingClientRect();
    return r.width > 0 && r.left < t.right && r.right > t.left && r.top < t.bottom && r.bottom > t.top;
  };
  const focused = document.activeElement?.matches("a, button, input, select, textarea") && under(document.activeElement);
  return (focused ? 100 : 0) + [...document.querySelectorAll("form button, .form-actions > *, .dialog-actions > *")].filter(under).length;
}

/** KIN-268: puts the toast on the bottom edge, or on the top one when it covers less there (styles: .notice). */
function place(toast: HTMLElement) {
  const at = (edge: string) => {
    toast.dataset.edge = edge;
    return covered(toast);
  };
  const bottom = at("bottom");
  if (bottom > 0 && at("top") >= bottom) toast.dataset.edge = "bottom";
}

/** One polite live region for success messages ("Project created."). Messages hide after a few seconds;
 *  repeating the same message re-announces it. */
export function NotifyProvider({ children }: { children: ReactNode }) {
  const [message, setMessage] = useState("");
  const [visible, setVisible] = useState(false);
  const toast = useRef<HTMLOutputElement>(null);
  const timers = useRef<number[]>([]);

  const notify = useCallback((m: string) => {
    timers.current.forEach(clearTimeout);
    setMessage("");
    setVisible(false);
    timers.current = [
      window.setTimeout(() => {
        setMessage(m); // empty first, so screen readers announce repeats
        setVisible(true);
      }, 30),
      window.setTimeout(() => setVisible(false), VISIBLE_MS),
      window.setTimeout(() => setMessage(""), VISIBLE_MS + LEAVE_MS),
    ];
  }, []);

  useEffect(() => () => timers.current.forEach(clearTimeout), []);

  // Placed before it is painted, and again when the focus or the page moves under it.
  useLayoutEffect(() => {
    if (!visible) return;
    const update = () => place(toast.current!);
    update();
    document.addEventListener("focusin", update);
    document.addEventListener("scroll", update, { passive: true, capture: true });
    window.addEventListener("resize", update); // a phone's keyboard opening
    return () => {
      window.removeEventListener("resize", update);
      document.removeEventListener("focusin", update);
      document.removeEventListener("scroll", update, { capture: true });
    };
  }, [visible]);

  return (
    <NotifyContext.Provider value={notify}>
      {children}
      {/* <output> is the native polite status region (implicit role="status"). */}
      <output ref={toast} className="notice" data-visible={visible && message ? "true" : "false"}>
        {message}
      </output>
    </NotifyContext.Provider>
  );
}

export function useNotify() {
  return useContext(NotifyContext);
}
