import { useCallback, useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode } from "react";

export interface TabItem {
  id: string;
  label: string;
  content: ReactNode;
}

/**
 * WAI-ARIA tabs with automatic activation (KIN-156): arrows move and select, Home/End jump; only the selected tab is
 * in the Tab order and only its panel is rendered. Controlled with `selected`/`onSelect` (e.g. from the URL).
 */
export function Tabs({
  label,
  tabs,
  selected,
  onSelect,
}: {
  label: string;
  tabs: TabItem[];
  selected?: string;
  /** `via` tells a click from the arrow keys: only a click may move focus into the panel (KIN-160). */
  onSelect?: (id: string, via: "pointer" | "keyboard") => void;
}) {
  const base = useId();
  const [own, setOwn] = useState(tabs[0]?.id);
  const current = tabs.find((x) => x.id === (selected ?? own)) ?? tabs[0];
  const refs = useRef(new Map<string, HTMLButtonElement>());
  // The arrow keys move focus to a tab once it is selected: a controlled owner may hold the change back (e.g. to ask
  // about unsaved changes), and focus must not land on a tab that is not the selected one.
  const focusNext = useRef<string | null>(null);
  const currentId = current?.id;
  useEffect(() => {
    if (currentId === undefined || focusNext.current !== currentId) return;
    focusNext.current = null;
    refs.current.get(currentId)?.focus();
  }, [currentId]);

  // KIN-179: a row wider than its box scrolls; data-more names the side(s) with hidden tabs, which fade out (styles.css).
  const [list, setList] = useState<HTMLDivElement | null>(null);
  const [more, setMore] = useState<"start" | "end" | "both">();
  const measure = useCallback(() => {
    if (!list) return;
    const start = list.scrollLeft > 1;
    const end = list.scrollLeft + list.clientWidth < list.scrollWidth - 1;
    setMore(start && end ? "both" : start ? "start" : end ? "end" : undefined);
  }, [list]);
  useEffect(() => {
    if (!list) return;
    // The observer reports the first size by itself, so the fade is measured without a render-time read.
    list.addEventListener("scroll", measure, { passive: true });
    const ro = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(measure);
    ro?.observe(list);
    return () => {
      list.removeEventListener("scroll", measure);
      ro?.disconnect();
    };
  }, [list, measure]);
  // The selected tab is in view (clear of the fade), also when the URL selects one that starts off-screen. Only the row
  // scrolls: scrollIntoView would scroll the page too.
  useEffect(() => {
    const tab = currentId === undefined ? undefined : refs.current.get(currentId);
    if (!list || !tab) return;
    const box = list.getBoundingClientRect();
    const at = tab.getBoundingClientRect();
    const fade = 32; // --scroll-fade
    if (at.left < box.left) list.scrollBy?.({ left: at.left - box.left - fade });
    else if (at.right > box.right) list.scrollBy?.({ left: at.right - box.right + fade });
  }, [list, currentId]);

  const choose = (id: string, focus = false) => {
    focusNext.current = focus ? id : null;
    if (selected === undefined) setOwn(id);
    onSelect?.(id, focus ? "keyboard" : "pointer");
  };
  const onKeyDown = (e: KeyboardEvent) => {
    const i = tabs.findIndex((x) => x.id === current?.id);
    const next =
      e.key === "ArrowRight" ? (i + 1) % tabs.length
      : e.key === "ArrowLeft" ? (i - 1 + tabs.length) % tabs.length
      : e.key === "Home" ? 0
      : e.key === "End" ? tabs.length - 1
      : -1;
    if (next < 0) return;
    e.preventDefault();
    choose(tabs[next]!.id, true);
  };

  return (
    <div className="tabs">
      <div ref={setList} role="tablist" aria-label={label} className="tab-list" data-more={more}>
        {tabs.map((x) => {
          const on = x.id === current?.id;
          return (
            <button
              key={x.id}
              ref={(el) => {
                if (el) refs.current.set(x.id, el);
                else refs.current.delete(x.id);
              }}
              type="button"
              role="tab"
              id={`${base}-tab-${x.id}`}
              aria-selected={on}
              aria-controls={on ? `${base}-panel` : undefined}
              tabIndex={on ? 0 : -1}
              className="tab"
              onClick={() => choose(x.id)}
              onKeyDown={onKeyDown}
            >
              {x.label}
            </button>
          );
        })}
      </div>
      {current && (
        <div role="tabpanel" id={`${base}-panel`} aria-labelledby={`${base}-tab-${current.id}`} tabIndex={0} className="tab-panel">
          {current.content}
        </div>
      )}
    </div>
  );
}
