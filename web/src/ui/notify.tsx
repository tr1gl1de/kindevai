import { Component, createContext, lazy, Suspense, useCallback, useContext, useId, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";

import { MAX, type Notice, type NoticeAction } from "./noticeRules";

const NoticeToasts = lazy(() => import("./NoticeToasts"));

/** A chunk that fails to load (offline, a redeploy) costs the notices only, never the app around them. */
class NoticesBoundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false };
  static getDerivedStateFromError() {
    return { failed: true };
  }
  render() {
    return this.state.failed ? null : this.props.children;
  }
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
      {announcer && shown.length > 0 && (
        <NoticesBoundary>
          <Suspense fallback={null}>
            <NoticeToasts shown={shown} announcer={announcer} remove={remove} />
          </Suspense>
        </NoticesBoundary>
      )}
    </span>
  );
}
