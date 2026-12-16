import { createContext, lazy, Suspense, useCallback, useContext, useId, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";

const NoticeToasts = lazy(() => import("./NoticeToasts"));

/** What the user can do about the message: "Undo", "Open". It must be reachable elsewhere too: a notice goes away. */
interface NoticeAction {
  label: string;
  run: () => void;
}
export interface Notice {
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

export const MAX = 3;
export const VISIBLE_MS = 6000;
export const ACTION_MS = 10_000;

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
export function place(region: HTMLElement) {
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

/** Where the notices show: the page's, or a dialog's own (the page is inert while one is open). */
export function NoticeRegion({ page = false }: { page?: boolean }) {
  const id = useId();
  const { notices, region, mount, remove } = useContext(NoticesContext);
  const [announcer, setAnnouncer] = useState<HTMLElement | null>(null);
  useLayoutEffect(() => mount(id, page), [mount, id, page]);
  const shown = region === id ? notices : [];
  return (
    <span ref={setAnnouncer} className="notices-host">
      {announcer && (
        <Suspense fallback={null}>
          <NoticeToasts shown={shown} announcer={announcer} remove={remove} />
        </Suspense>
      )}
    </span>
  );
}
