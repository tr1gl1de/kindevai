import { createContext, useCallback, useContext, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type FocusEvent, type ReactNode } from "react";
import { DURATION } from "./motion/motion";

/** What the user can do about the message: "Undo", "Open". It must be reachable elsewhere too: a notice goes away. */
interface NoticeAction {
  label: string;
  run: () => void;
}
interface Notice {
  id: number;
  message: string;
  action?: NoticeAction;
}
type Notify = (message: string, options?: { action?: NoticeAction }) => void;

const NotifyContext = createContext<Notify>(() => {});
const NoticesContext = createContext({
  notices: [] as Notice[],
  /** The region that shows the notices: the dialog's on top (mounted last), else the page's. */
  region: undefined as string | undefined,
  mount: (_id: string, _page: boolean) => () => {},
  remove: (_id: number) => {},
});

const MAX = 3;
const VISIBLE_MS = 6000;
const ACTION_MS = 10_000;

/**
 * How much of what the user needs next lies under the notices: the focused control weighs most, then every button a
 * form or a dialog ends with.
 */
function covered(region: Element): number {
  const t = region.getBoundingClientRect();
  const under = (el: Element) => {
    const r = el.getBoundingClientRect();
    return !region.contains(el) && r.width > 0 && r.left < t.right && r.right > t.left && r.top < t.bottom && r.bottom > t.top;
  };
  const focused = document.activeElement?.matches("a, button, input, select, textarea") && under(document.activeElement);
  return (focused ? 100 : 0) + [...document.querySelectorAll("form button, .form-actions > *, .dialog-actions > *")].filter(under).length;
}

/** KIN-268: puts the notices on the bottom edge, or on the top one when they cover less there (styles: .notices). */
function place(region: HTMLElement) {
  const at = (edge: string) => {
    region.dataset.edge = edge;
    return covered(region);
  };
  const bottom = at("bottom");
  if (bottom > 0 && at("top") >= bottom) region.dataset.edge = "bottom";
}

/**
 * Short messages about what was done ("Project created."), up to three at once, each leaving by itself (KIN-270). They
 * show in the dialog on top, whose page behind is inert, else on the page.
 */
export function NotifyProvider({ children }: { children: ReactNode }) {
  const [notices, setNotices] = useState<Notice[]>([]);
  const [regions, setRegions] = useState<string[]>([]);
  const last = useRef(0);
  const notify = useCallback<Notify>((message, { action } = {}) => {
    if (!message) return; // e.g. a cancelled step-up (KIN-442): it has been said already
    const id = ++last.current;
    setNotices((all) => {
      const rest = all.filter((n) => n.message !== message); // a repeat is announced again, not stacked
      // The oldest makes room, one with an action only when all have one.
      if (rest.length >= MAX) rest.splice(Math.max(0, rest.findIndex((n) => !n.action)), 1);
      return [...rest, { id, message, action }];
    });
  }, []);
  const remove = useCallback((id: number) => setNotices((all) => all.filter((n) => n.id !== id)), []);
  const mount = useCallback((id: string, page: boolean) => {
    setRegions((all) => (page ? [id, ...all] : [...all, id]));
    return () => setRegions((all) => all.filter((x) => x !== id));
  }, []);
  const region = regions.at(-1);
  const value = useMemo(() => ({ notices, region, mount, remove }), [notices, region, mount, remove]);
  return (
    <NotifyContext.Provider value={notify}>
      <NoticesContext.Provider value={value}>
        {children}
        <NoticeRegion page />
      </NoticesContext.Provider>
    </NotifyContext.Provider>
  );
}

export function useNotify() {
  return useContext(NotifyContext);
}

/** A polite live region for the notices; ui/Dialog has its own, as the page's is inert while a dialog is open. */
export function NoticeRegion({ page = false }: { page?: boolean }) {
  const id = useId();
  const { notices, region, mount, remove } = useContext(NoticesContext);
  const ref = useRef<HTMLOutputElement>(null);
  const cameFrom = useRef<Element | null>(null);
  const [focused, setFocused] = useState(false);
  const [hovered, setHovered] = useState(false);
  useLayoutEffect(() => mount(id, page), [mount, id, page]);
  const shown = region === id ? notices : [];
  const count = shown.length;

  // Placed before they are painted, and again when the focus or the page moves under them.
  useLayoutEffect(() => {
    const el = ref.current;
    if (!count || !el) return;
    const update = () => place(el);
    // Clicks go through a notice (KIN-268), so it gets no pointer events of its own to pause on.
    const onMove = (e: PointerEvent) => {
      const r = el.getBoundingClientRect();
      setHovered(e.pointerType !== "touch" && e.clientX >= r.left && e.clientX <= r.right && e.clientY >= r.top && e.clientY <= r.bottom);
    };
    update();
    document.addEventListener("pointermove", onMove);
    document.addEventListener("focusin", update);
    document.addEventListener("scroll", update, { passive: true, capture: true });
    window.addEventListener("resize", update); // a phone's keyboard opening
    return () => {
      document.removeEventListener("pointermove", onMove);
      window.removeEventListener("resize", update);
      document.removeEventListener("focusin", update);
      document.removeEventListener("scroll", update, { capture: true });
      setHovered(false);
    };
  }, [count]);

  const onFocus = (e: FocusEvent) => {
    if (!ref.current?.contains(e.relatedTarget)) cameFrom.current = e.relatedTarget;
    setFocused(true);
  };
  const act = (n: Notice) => {
    const back = cameFrom.current?.isConnected ? cameFrom.current : document.querySelector(".page-heading");
    if (ref.current?.contains(document.activeElement)) (back as HTMLElement | null)?.focus();
    setFocused(false);
    remove(n.id);
    n.action?.run();
  };
  return (
    // <output> is the native polite status region; not atomic: only the new message is read.
    <output ref={ref} className="notices" aria-atomic="false">
      {shown.map((n) => (
        <NoticeItem key={n.id} notice={n} paused={focused || hovered} onAction={() => act(n)} onFocus={onFocus} onBlur={() => setFocused(false)} onGone={remove} />
      ))}
    </output>
  );
}

function NoticeItem({ notice, paused, onAction, onFocus, onBlur, onGone }: {
  notice: Notice;
  paused: boolean;
  onAction: () => void;
  onFocus: (e: FocusEvent) => void;
  onBlur: () => void;
  onGone: (id: number) => void;
}) {
  const { id, message, action } = notice;
  const left = useRef(action ? ACTION_MS : VISIBLE_MS);
  const [leaving, setLeaving] = useState(false);
  useEffect(() => {
    if (leaving) {
      // It fades out with its message still in it (KIN-161).
      const timer = setTimeout(() => onGone(id), DURATION.base);
      return () => clearTimeout(timer);
    }
    if (paused) return;
    const since = Date.now();
    const timer = setTimeout(() => setLeaving(true), left.current);
    return () => {
      clearTimeout(timer);
      left.current -= Date.now() - since;
    };
  }, [paused, leaving, id, onGone]);
  return (
    <span className="notice" data-leaving={leaving || undefined}>
      <span className="notice-text">{message}</span>
      {action && (
        <button type="button" className="notice-action" onClick={onAction} onFocus={onFocus} onBlur={onBlur}>
          {action.label}
        </button>
      )}
    </span>
  );
}
