import { Component, createContext, lazy, Suspense, useCallback, useContext, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";

import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";

import { BareButton } from "./Button";
import { MAX, type Notice, type NoticeAction } from "./noticeRules";
import { retryStale, type OldBecause } from "./stale";
import { useMediaQuery } from "./useMediaQuery";

const loadToasts = () => lazy(() => import("./NoticeToasts"));
let NoticeToasts = loadToasts();

/**
 * A chunk that fails to load (offline, a redeploy) costs the notices only, never the app around them; the pinned one stands
 * by itself. After a failure the next change of the stack asks for the chunk again (the boundary's key), three times at most.
 */
let failures = 0;
class NoticesBoundary extends Component<{ children: ReactNode; fallback: ReactNode }, { failed?: boolean }> {
  state: { failed?: boolean } = {};
  static getDerivedStateFromError() {
    return { failed: true };
  }
  componentDidCatch() {
    if (failures++ < 3) NoticeToasts = loadToasts();
  }
  render() {
    return this.state.failed ? this.props.fallback : this.props.children;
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
  /** The place of the pinned one under the header, where the shell has it. */
  line: null as HTMLElement | null,
  setLine: (_el: HTMLElement | null) => {},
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
  const [line, setLine] = useState<HTMLElement | null>(null);
  const value = useMemo(() => ({ notices, region, mount, remove, line, setLine }), [notices, region, mount, remove, line]);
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

/** KIN-574: whether the app has something on the screen that may be out of date, and why (app/StaleNotice.tsx). */
export const PinnedNotice = createContext<OldBecause>(false);

/**
 * KIN-581: where the shell has a header alone (below 1024 px) the pinned notice stands in a line under it instead of over the
 * page: it may stay for long, and a small screen has no corner to spare. --notice-line is the height it takes from the page.
 */
export function NoticeLine() {
  const { setLine } = useContext(NoticesContext);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = ref.current!;
    const root = document.documentElement.style;
    setLine(el);
    const size = new ResizeObserver(() => root.setProperty("--notice-line", `${el.offsetHeight}px`));
    size.observe(el);
    return () => {
      size.disconnect();
      root.removeProperty("--notice-line");
      setLine(null);
    };
  }, [setLine]);
  return <div ref={ref} className="notice-line" />;
}

/** Where the notices show: the page's, or a dialog's own (the page is inert while one is open). */
export function NoticeRegion({ page = false }: { page?: boolean }) {
  const id = useId();
  const { notices, region, mount, remove, line } = useContext(NoticesContext);
  const [announcer, setAnnouncer] = useState<HTMLElement | null>(null);
  useLayoutEffect(() => mount(id, page), [mount, id, page]);
  const top = region === id;
  const shown = top ? notices : [];
  const old = useContext(PinnedNotice);
  const pinned = top && old;
  const under = useMediaQuery("(max-width: 1023.98px)") && page ? line : null;
  const { t } = useTranslation();
  // Until the chunk is there, or without it: the words and the action, from the first load.
  const words = pinned && (
    <>
      <output className="notice-text">{t(`app.${pinned}`)}</output>
      {pinned === "stale" && (
        <BareButton className="notice-action" onMouseDown={(e) => e.preventDefault()} onClick={retryStale}>
          {t("app.refresh")}
        </BareButton>
      )}
    </>
  );
  const alone = words && (under
    ? createPortal(<section className="notice" aria-label={t("app.state")}>{words}</section>, under)
    : <ol className="notices"><li className="notice">{words}</li></ol>);
  return (
    <span ref={setAnnouncer} className="notices-host">
      {announcer && (shown.length > 0 || !!pinned) && (
        <NoticesBoundary key={failures} fallback={alone}>
          <Suspense fallback={alone}>
            <NoticeToasts shown={shown} pinned={pinned} line={under} announcer={announcer} remove={remove} />
          </Suspense>
        </NoticesBoundary>
      )}
    </span>
  );
}
