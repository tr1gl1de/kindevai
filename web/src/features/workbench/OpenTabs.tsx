import { useEffect, useRef } from "react";
import { useTranslation } from "react-i18next";
import { Link, useMatch, useNavigate } from "react-router";
import { BareButton } from "../../ui/Button";
import { Icon } from "../../ui/Icon";
import { closeIcon, overviewIcon } from "../../ui/icons";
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

  const close = (id: string) => {
    const at = tabs.findIndex((x) => x.id === id);
    const rest = tabs.filter((x) => x.id !== id);
    setTabs(rest);
    if (id !== currentId) return;
    closed.current = id;
    const next = rest[Math.min(at, rest.length - 1)];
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
                <span className="nav-text">{name}</span>
              </Link>
              <BareButton className="wb-tab-close" aria-label={t("workbench.closeTab", { name })} onClick={() => close(x.id)}>
                <Icon of={closeIcon} size={14} />
              </BareButton>
            </li>
          );
        })}
      </ul>
    </nav>
  );
}
