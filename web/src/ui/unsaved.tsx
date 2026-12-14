import { createContext, useCallback, useContext, useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { useLocation, useNavigate } from "react-router";
import { ConfirmDialog } from "./ConfirmDialog";

interface Guard {
  /** Records whether the form with this key holds unsaved changes. */
  mark: (key: string, dirty: boolean) => void;
  /** Runs leave() now, or after the user agrees to discard the unsaved changes. */
  confirmLeave: (leave: () => void) => void;
}

const GuardContext = createContext<Guard | null>(null);

/** Reports a form's unsaved changes to the surrounding UnsavedChangesGuard (a no-op without one). */
export function useUnsavedChanges(dirty: boolean) {
  const guard = useContext(GuardContext);
  const key = useId();
  useEffect(() => {
    guard?.mark(key, dirty);
    return () => guard?.mark(key, false);
  }, [guard, key, dirty]);
}

/** Runs an in-page "leave" (e.g. a tab change) through the guard; without a guard it just runs. */
export function useConfirmLeave(): (leave: () => void) => void {
  const guard = useContext(GuardContext);
  return useCallback((leave: () => void) => (guard ? guard.confirmLeave(leave) : leave()), [guard]);
}

/** A same-app link the router would follow (not a new tab, download, other origin or modified click). */
function appLink(ev: MouseEvent): string | null {
  if (ev.defaultPrevented || ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return null;
  const a = (ev.target as Element | null)?.closest?.("a[href]");
  if (!(a instanceof HTMLAnchorElement) || (a.target && a.target !== "_self") || a.hasAttribute("download")) return null;
  const url = new URL(a.href, window.location.href);
  if (url.origin !== window.location.origin) return null;
  return url.pathname + url.search + url.hash;
}

/**
 * KIN-160: holds back leaving a page with unsaved form changes. In-page changes (tabs) ask through useConfirmLeave,
 * in-app links are caught before the router sees the click, and closing or reloading the tab gets the browser's own
 * prompt. The browser's Back button is not intercepted (a declarative router cannot block it).
 */
export function UnsavedChangesGuard({ children }: { children: ReactNode }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const location = useLocation();
  const dirty = useRef(new Set<string>());
  const [anyDirty, setAnyDirty] = useState(false);
  const [pending, setPending] = useState<(() => void) | null>(null);

  const guard = useMemo<Guard>(
    () => ({
      mark: (key, on) => {
        if (on) dirty.current.add(key);
        else dirty.current.delete(key);
        setAnyDirty(dirty.current.size > 0);
      },
      confirmLeave: (leave) => {
        if (dirty.current.size === 0) leave();
        else setPending(() => leave);
      },
    }),
    [],
  );

  useEffect(() => {
    if (!anyDirty) return;
    const here = location.pathname + location.search + location.hash;
    const onClick = (ev: MouseEvent) => {
      const to = appLink(ev);
      if (!to || to === here) return;
      ev.preventDefault();
      ev.stopPropagation();
      setPending(() => () => void navigate(to));
    };
    const onUnload = (ev: BeforeUnloadEvent) => ev.preventDefault();
    document.addEventListener("click", onClick, true);
    window.addEventListener("beforeunload", onUnload);
    return () => {
      document.removeEventListener("click", onClick, true);
      window.removeEventListener("beforeunload", onUnload);
    };
  }, [anyDirty, location, navigate]);

  return (
    <GuardContext.Provider value={guard}>
      {children}
      {pending && (
        <ConfirmDialog
          title={t("unsaved.title")}
          text={t("unsaved.text")}
          confirmLabel={t("unsaved.discard")}
          cancelLabel={t("unsaved.keep")}
          onCancel={() => setPending(null)}
          onConfirm={() => {
            // Forms that the leave unmounts unmark themselves; one that stays mounted keeps guarding its draft.
            const leave = pending;
            setPending(null);
            leave();
          }}
        />
      )}
    </GuardContext.Provider>
  );
}
