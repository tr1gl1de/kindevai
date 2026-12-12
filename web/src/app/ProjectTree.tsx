import { useRef, useState, type KeyboardEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { useProjects } from "../features/projects/api";
import { useTasks } from "../features/tasks/api";

/**
 * Projects → tasks tree of the wide sidebar (KIN-136), WAI-ARIA tree pattern: one tab stop (roving tabindex),
 * Up/Down move, Right opens a project or enters it, Left closes it or returns to the project, Home/End jump,
 * Enter/Space open a project or follow a task link. A project's tasks load when it first opens; the current task's
 * project opens by itself and the task is marked as the current page.
 */
export function ProjectTree({ currentTaskId, currentProjectId }: { currentTaskId: string | null; currentProjectId: string | null }) {
  const { t } = useTranslation();
  const projects = useProjects();
  // Explicit open/close per project; the current task's project is open until the user closes it.
  const [toggled, setToggled] = useState<Record<string, boolean>>({});
  const [active, setActive] = useState<string | null>(null);
  const treeRef = useRef<HTMLUListElement>(null);
  const isOpen = (id: string) => toggled[id] ?? id === currentProjectId;
  const setOpen = (id: string, open: boolean) => setToggled((m) => ({ ...m, [id]: open }));

  const list = projects.data ?? [];
  // The tab stop: the focused item if it is still shown, else the current task, else the first project.
  // Keys: "p:<project>" and "t:<project>/<task>"; a task is shown while its project is open.
  const shown = (key: string) => {
    const project = key.startsWith("p:") ? key.slice(2) : key.slice(2, key.indexOf("/"));
    return list.some((p) => p.id === project) && (key.startsWith("p:") || isOpen(project));
  };
  const tabStop =
    (active && shown(active) && active) ||
    (currentTaskId && currentProjectId && isOpen(currentProjectId) ? `t:${currentProjectId}/${currentTaskId}` : null) ||
    (list[0] ? `p:${list[0].id}` : null);

  const items = () => Array.from(treeRef.current?.querySelectorAll<HTMLElement>('[role="treeitem"]') ?? []);
  const focusItem = (el: HTMLElement | undefined) => {
    if (!el) return;
    setActive(el.dataset.key ?? null);
    el.focus();
  };

  const onKeyDown = (e: KeyboardEvent<HTMLUListElement>) => {
    const el = (e.target as HTMLElement).closest<HTMLElement>('[role="treeitem"]');
    if (!el) return;
    const all = items();
    const i = all.indexOf(el);
    const project = el.dataset.key?.startsWith("p:") ? el.dataset.key.slice(2) : null;
    switch (e.key) {
      case "ArrowDown":
        focusItem(all[i + 1]);
        break;
      case "ArrowUp":
        focusItem(all[i - 1]);
        break;
      case "Home":
        focusItem(all[0]);
        break;
      case "End":
        focusItem(all.at(-1));
        break;
      case "ArrowRight":
        if (project && !isOpen(project)) setOpen(project, true);
        else if (project && all[i + 1]?.dataset.parent === project) focusItem(all[i + 1]);
        break;
      case "ArrowLeft":
        if (project && isOpen(project)) setOpen(project, false);
        else if (el.dataset.parent) focusItem(all.find((x) => x.dataset.key === `p:${el.dataset.parent}`));
        break;
      case "Enter":
      case " ":
        if (project) setOpen(project, !isOpen(project));
        else if (e.key === " ") el.click();
        else return; // the task link follows itself
        break;
      default:
        return;
    }
    e.preventDefault();
    e.stopPropagation();
  };

  return (
    <div className="project-tree-wrap">
      <p id="project-tree-title" className="tree-title">
        {t("workspace.treeLabel")}
      </p>
      {projects.isPending ? (
        <TreeSkeleton />
      ) : projects.isError ? (
        <p className="muted small tree-note">{t("workspace.projectsError")}</p>
      ) : !list.length ? (
        <p className="muted small tree-note">{t("workspace.projectsEmpty")}</p>
      ) : (
        <ul
          ref={treeRef}
          role="tree"
          aria-labelledby="project-tree-title"
          className="project-tree"
          onKeyDown={onKeyDown}
          onFocus={(e) => {
            const key = (e.target as HTMLElement).dataset.key;
            if (key) setActive(key);
          }}
        >
          {list.flatMap((p) => {
            const open = isOpen(p.id);
            const key = `p:${p.id}`;
            const item = (
              <li
                key={p.id}
                role="treeitem"
                aria-level={1}
                aria-expanded={open}
                aria-labelledby={`tree-project-${p.id}`}
                tabIndex={tabStop === key ? 0 : -1}
                data-key={key}
                className="tree-project"
              >
                {/* The keyboard opens projects at the tree (roving tabindex, onKeyDown above); the click is the mouse twin. */}
                {/* oxlint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-static-element-interactions */}
                <span
                  id={`tree-project-${p.id}`}
                  className="tree-row"
                  onClick={(e) => {
                    const project = e.currentTarget.parentElement;
                    // Closing hides a focused task: focus goes to its project instead of the page body.
                    const focused = document.activeElement as HTMLElement | null;
                    if (open && project && focused?.dataset.parent === p.id) project.focus();
                    setActive(key);
                    setOpen(p.id, !open);
                  }}
                >
                  <svg className="tree-chevron" aria-hidden="true" focusable="false" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round">
                    <path d="M6 4l4 4-4 4" />
                  </svg>
                  {p.name}
                </span>
              </li>
            );
            // KIN-164: the tasks follow their project instead of sitting inside it, so the project item's content is
            // just its name (WCAG 2.5.3 label in name); aria-level carries the nesting (WAI-ARIA tree pattern).
            if (!open) return [item];
            return [
              item,
              <li key={`${p.id}-tasks`} role="none">
                <ProjectTasks projectId={p.id} currentTaskId={currentTaskId} tabStop={tabStop} />
              </li>,
            ];
          })}
        </ul>
      )}
    </div>
  );
}

function ProjectTasks({ projectId, currentTaskId, tabStop }: { projectId: string; currentTaskId: string | null; tabStop: string | null }) {
  const { t } = useTranslation();
  const tasks = useTasks({ projectId, state: "" }, false);
  return (
    // The ARIA tree pattern requires role="group" for a treeitem's children.
    // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role
    <ul role="group" className="tree-group">
      {tasks.isPending ? (
        <li role="none" className="tree-skeleton-row tree-skeleton-task">
          <span className="visually-hidden">{t("app.loading")}</span>
          <span className="skeleton-block" aria-hidden="true" style={{ width: "55%" }} />
        </li>
      ) : tasks.isError ? (
        <li role="none" className="muted small tree-note">
          {t("workspace.tasksError")}
        </li>
      ) : !tasks.data.tasks.length ? (
        <li role="none" className="muted small tree-note">
          {t("workspace.tasksEmpty")}
        </li>
      ) : (
        tasks.data.tasks.map((task, i, all) => (
          <li key={task.id} role="none">
            <Link
              to={`/tasks/${encodeURIComponent(task.id)}`}
              role="treeitem"
              aria-level={2}
              aria-posinset={i + 1}
              aria-setsize={all.length}
              aria-current={task.id === currentTaskId ? "page" : undefined}
              aria-selected={task.id === currentTaskId}
              tabIndex={tabStop === `t:${projectId}/${task.id}` ? 0 : -1}
              data-key={`t:${projectId}/${task.id}`}
              data-parent={projectId}
              className="tree-task"
            >
              <span className="tree-task-title">
                {task.youtrackIssue ? `${task.youtrackIssue} · ${task.title}` : task.title}
              </span>
            </Link>
          </li>
        ))
      )}
    </ul>
  );
}

/** KIN-187: the tree's shape while its projects load — rows the height of the real ones, so the sidebar does not jump. */
function TreeSkeleton() {
  const { t } = useTranslation();
  return (
    <div className="tree-skeleton" aria-busy="true">
      <span className="visually-hidden">{t("app.loading")}</span>
      {["62%", "48%", "70%"].map((w) => (
        <div key={w} className="tree-skeleton-row" aria-hidden="true">
          <span className="skeleton-block" style={{ width: w }} />
        </div>
      ))}
    </div>
  );
}
