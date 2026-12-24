import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useMatch, useNavigate } from "react-router";
import { BareButton } from "../../ui/Button";
import { Icon } from "../../ui/Icon";
import { agentIcon, blockedIcon, closeIcon, inboxIcon, overviewIcon } from "../../ui/icons";
import { Menu } from "../../ui/Menu";
import { useWaiting } from "../inbox/useWaiting";
import { useKeepFocus } from "../machines/show";
import { useAgentQueues } from "../queues/api";
import { useTask } from "../tasks/queries";
import { useKept } from "./useKept";

const isTabs = (v: unknown): v is OpenTask[] =>
  Array.isArray(v) && v.length <= MAX_TABS && v.every((x) => typeof x?.id === "string" && typeof x?.title === "string");

/** At most this many tasks stay open; opening one more closes the oldest. */
export const MAX_TABS = 12;

export interface OpenTask {
  id: string;
  title: string;
}

/**
 * The tasks the person has open, like files in an editor (owner, 15.12.2026: "several open tabs, to switch quickly
 * between tasks"). Links, not an ARIA tablist: each opens an address of its own. "Start" is always first. Opening a task
 * adds its tab; the list is remembered per person in this browser.
 */
export function OpenTabs({ userId }: { userId: string }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [tabs, setTabs] = useKept<OpenTask[]>("tabs", userId, [], isTabs);
  const currentId = useMatch("/tasks/:id/*")?.params.id ?? null;
  const home = useMatch("/") !== null;
  const title = useTask(currentId ?? "", currentId !== null).data?.task.title;

  // The tab just closed while its page is still the current one: not opened again on the way to its neighbour.
  const closed = useRef<string | null>(null);
  // A tab appears once its task is known (a task that does not exist leaves none) and follows its title.
  useEffect(() => {
    if (closed.current !== currentId) closed.current = null;
    if (!currentId || !title || closed.current === currentId) return;
    setTabs((prev) => {
      const known = prev.find((x) => x.id === currentId);
      if (known?.title === title) return prev;
      const tab = { id: currentId, title };
      return known ? prev.map((x) => (x.id === currentId ? tab : x)) : [...prev, tab].slice(-MAX_TABS);
    });
  }, [currentId, title, setTabs]);

  const mark = useTabMarks();

  // Closing leaves the pressed control behind: the focus goes to the tab that stands for what was closed.
  const [handOver, setHandOver] = useState<{ n: number; to?: string }>({ n: 0 });
  useKeepFocus(handOver.n, handOver.to);
  const focusTab = (id: string | undefined) =>
    setHandOver(({ n }) => ({ n: n + 1, to: `.wb-tabs a[href="${id ? `/tasks/${encodeURIComponent(id)}` : "/"}"]` }));

  const close = (id: string) => {
    const at = tabs.findIndex((x) => x.id === id);
    const rest = tabs.filter((x) => x.id !== id);
    setTabs(rest);
    const next = rest[Math.min(at, rest.length - 1)];
    if (id !== currentId) return focusTab(next?.id); // the current one: the new page takes the focus
    closed.current = id;
    void navigate(next ? `/tasks/${encodeURIComponent(next.id)}` : "/");
  };

  return (
    <nav className="wb-tabs" aria-label={t("workbench.openTasks")}>
      <ul>
        <li className="wb-tab" data-current={home || undefined}>
          <Link to="/" aria-current={home ? "page" : undefined}>
            <Icon of={overviewIcon} size={16} />
            <span className="nav-text">{t("workbench.start")}</span>
          </Link>
        </li>
        {tabs.map((x) => {
          const name = x.title || t("workbench.untitled");
          const current = x.id === currentId;
          return (
            <li key={x.id} className="wb-tab" data-current={current || undefined}>
              <Link to={`/tasks/${encodeURIComponent(x.id)}`} aria-current={current ? "page" : undefined} title={name}>
                {mark(x.id)}
                <span className="nav-text">{name}</span>
              </Link>
              <BareButton className="wb-tab-close" aria-label={t("workbench.closeTab", { name })} onClick={() => close(x.id)}>
                <Icon of={closeIcon} size={14} />
              </BareButton>
            </li>
          );
        })}
      </ul>
      {tabs.length > 1 && (
        // Every open task and "close the others", where the row has no room left (the editors' tab list).
        <div className="wb-tabs-more">
          <Menu label={t("workbench.allTabs")} items={[
            ...tabs.map((x) => ({ id: x.id, label: x.title || t("workbench.untitled"), onSelect: () => void navigate(`/tasks/${encodeURIComponent(x.id)}`) })),
            { id: "close-others", label: t("workbench.closeOthers"), disabled: !currentId, onSelect: () => {
              setTabs((prev) => prev.filter((x) => x.id === currentId));
              focusTab(currentId ?? undefined);
            } },
          ]} />
        </div>
      )}
    </nav>
  );
}

/**
 * A task tab's mark (KIN-399): it needs you, an agent works on it, or it stands still, so that the eye finds it among the
 * tabs. Shape and a hidden word, as everywhere (ux.md); from what the left panel reads anyway, no request of its own.
 */
function useTabMarks() {
  const { t } = useTranslation();
  const waiting = useWaiting();
  const queues = useAgentQueues(15_000);
  const needs = new Set<string>();
  const stuck = new Set<string>();
  for (const item of waiting.items) {
    for (const e of item.entries) {
      if (e.type === "approval") needs.add(e.approval.taskId);
      if (e.type === "blocker" && e.blocker.taskId) needs.add(e.blocker.taskId); // only what the person can lift is among the items
    }
  }
  // Their own tasks that somebody else has to move.
  for (const b of waiting.blockers.data?.blockers ?? []) if (b.taskId && !b.actionable && b.who.kind !== "system") stuck.add(b.taskId);
  const running = new Set((queues.data?.running ?? []).map((q) => q.taskId));
  return (id: string) => {
    const [icon, word] = needs.has(id) ? [inboxIcon, "workbench.markNeedsYou"] as const
      : stuck.has(id) ? [blockedIcon, "workbench.markStuck"] as const
      : running.has(id) ? [agentIcon, "workbench.markWorking"] as const : [undefined, undefined];
    if (!icon) return null;
    return (
      <>
        <Icon of={icon} size={14} className="wb-tab-mark" />
        <span className="visually-hidden">{t(word)}: </span>
      </>
    );
  };
}
