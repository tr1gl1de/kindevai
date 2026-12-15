import * as RadixTabs from "@radix-ui/react-tabs";
import { useEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { Icon, type IconNode } from "./Icon";
import { DURATION } from "./motion/motion";
import { useEnterMotion } from "./motion/useEnterMotion";
import { useTabRow } from "./useTabRow";

export interface TabItem {
  id: string;
  label: string;
  icon?: IconNode;
  content: ReactNode;
}

/**
 * WAI-ARIA tabs with automatic activation (KIN-156) on the Radix tabs (KIN-432): arrows move and select, Home/End jump;
 * only the selected tab is in the Tab order and only its panel is rendered. Controlled with `selected`/`onSelect` (e.g.
 * from the URL). Radix draws the roles, ids and the panel; choosing stays ours, as it was: Radix moves the focus before
 * the owner has agreed to a change, asks twice for one click on a tab the owner holds back (press, then focus), selects on
 * the press instead of the click (a screen reader's or voice control's click has no press) and never asks again for the
 * tab already selected (a page moves the focus into its panel then, KIN-160). So a click, Enter and Space choose here,
 * once each, and the arrows select here too.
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

  const [list, setList] = useState<HTMLDivElement | null>(null);
  const more = useTabRow(list, (id) => refs.current.get(id), currentId);

  // The new panel comes from the side its tab is on (KIN-272).
  const panel = useRef<HTMLDivElement>(null);
  const at = (id: string | undefined) => tabs.findIndex((x) => x.id === id);
  useEnterMotion(panel, currentId, (from) => ({ opacity: 0, transform: `translateX(${at(currentId) < at(from) ? -8 : 8}px)` }), DURATION.fast);

  const choose = (id: string, focus = false) => {
    focusNext.current = focus ? id : null;
    if (selected === undefined) setOwn(id);
    onSelect?.(id, focus ? "keyboard" : "pointer");
  };
  const onKeyDown = (e: KeyboardEvent, id: string) => {
    if (e.key === "Enter" || e.key === " ") {
      // As the button's own click did; preventDefault keeps Radix (and the browser's click) from choosing a second time.
      e.preventDefault();
      choose(id);
      return;
    }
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
    <RadixTabs.Root className="tabs" value={current?.id ?? ""} activationMode="manual">
      <RadixTabs.List ref={setList} aria-label={label} className="tab-list" data-more={more}>
        {tabs.map((x) => (
          <RadixTabs.Trigger
            key={x.id}
            value={x.id}
            ref={(el) => {
              if (el) refs.current.set(x.id, el);
              else refs.current.delete(x.id);
            }}
            tabIndex={x.id === current?.id ? 0 : -1}
            // Only the selected tab's panel exists; Radix would point every tab at one.
            {...(x.id === current?.id ? {} : { "aria-controls": undefined })}
            className="tab"
            onKeyDown={(e) => onKeyDown(e, x.id)}
            onMouseDown={(e) => {
              if (e.button !== 0 || e.ctrlKey) return;
              // Radix would choose on the press; the press only focuses, as the browser does, and the click chooses.
              e.preventDefault();
              e.currentTarget.focus();
            }}
            onClick={() => choose(x.id)}
          >
            {x.icon && <Icon of={x.icon} />}
            {x.label}
          </RadixTabs.Trigger>
        ))}
      </RadixTabs.List>
      {current && (
        <RadixTabs.Content ref={panel} value={current.id} className="tab-panel">
          {current.content}
        </RadixTabs.Content>
      )}
    </RadixTabs.Root>
  );
}
