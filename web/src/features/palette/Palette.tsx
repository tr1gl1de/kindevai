import { Command, CommandGroup, CommandInput, CommandItem, CommandList } from "cmdk";
import { useEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, useLocation } from "react-router";
import type { Runner } from "../../api/types";
import { NavIcon } from "../../app/NavIcon";
import { navPath, navSections } from "../../app/navigation";
import { Button } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";
import { Icon } from "../../ui/Icon";
import { addIcon, queuesIcon, searchIcon } from "../../ui/icons";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { useProjects } from "../projects/api";
import { useRunners } from "../runners/queries";
import { sections } from "../settings/sections";
import { useTasks } from "../tasks/api";
import { stateLine } from "../tasks/ownerState";
import { useHolds } from "../tasks/useHolds";
import { find, type Entry, type Group } from "./search";
import "./palette.css";

export interface PaletteProps {
  owner: boolean;
  onClose: () => void;
  /** The shortcut, which closes the palette too; handed over, as a shared module would cost the first visit a chunk. */
  isPaletteKey: (e: globalThis.KeyboardEvent) => boolean;
}

interface Row extends Entry {
  icon: ReactNode;
  /** At the end of the line: the state of a task or a machine. */
  status?: string;
}

interface Source<T> {
  data: T | undefined;
  isError: boolean;
  isLoading: boolean;
  failureCount: number;
  refetch: () => unknown;
}

/** While nothing is typed: a few of each, the rest is found by typing. */
const FIRST = 5;

/**
 * The command palette (KIN-283). Every result is a link, so nothing is approved, stopped or deleted from here, and a page
 * with unsaved changes asks before it is left. The lists are the server's answers for this user; the machines are the
 * Owner's, so nobody else asks for them.
 */
export function Palette(props: PaletteProps) {
  return props.owner ? <OwnerPalette {...props} /> : <PaletteDialog {...props} />;
}

function OwnerPalette(props: PaletteProps) {
  return <PaletteDialog {...props} machines={useRunners()} />;
}

const none: Source<Runner[]> = { data: [], isError: false, isLoading: false, failureCount: 0, refetch: () => undefined };

function PaletteDialog({ owner, onClose, isPaletteKey, machines = none }: PaletteProps & { machines?: Source<Runner[]> }) {
  const { t } = useTranslation();
  const input = useRef<HTMLInputElement>(null);
  const [query, setQuery] = useState("");
  const [chosen, setChosen] = useState("");
  const projects = useProjects();
  const tasks = useTasks({ projectId: "", state: "" }, false);
  const { byTask: holds } = useHolds();
  const loading = useFirstLoad(projects, tasks, machines);
  const held = loading && !query.trim(); // typing searches what is there already

  // On the window: the focus may be on the dialog's own buttons.
  useEffect(() => {
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (!isPaletteKey(e)) return;
      e.preventDefault();
      if (!e.repeat) onClose(); // held down, it would open and close in turns
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  });

  // From the list of tasks the new one keeps its filters, so also the project.
  const here = useLocation();
  const newTask = new URLSearchParams(here.pathname === navPath.tasks ? here.search : "");
  newTask.set("new", "1");

  const projectName = new Map((projects.data ?? []).map((p) => [p.id, p.name]));
  const canCreate = (projects.data ?? []).some((p) => p.canStartAgent ?? (p.myRole === "owner" || p.myRole === "project_admin"));
  const plus = <Icon of={addIcon} className="nav-icon" />;
  const page = (to: string, label: string, icon: ReactNode, hint?: string): Row => ({ id: `page:${to}`, to, label, icon, hint });

  const groups: Group<Row>[] = [
    {
      name: t("palette.tasks"),
      first: FIRST,
      entries: (tasks.data?.tasks ?? []).map((task) => {
        const key = task.issue?.key ?? task.youtrackIssue;
        return {
          id: `task:${task.id}`,
          to: `/tasks/${encodeURIComponent(task.id)}`,
          label: key ? `${key} · ${task.title}` : task.title,
          hint: projectName.get(task.projectId),
          icon: <NavIcon page="tasks" />,
          status: stateLine(t, task.state, { reason: task.blockReason, holds: holds.get(task.id) }, owner),
        };
      }),
    },
    {
      name: t("palette.actions"),
      entries: [
        ...(canCreate ? [{ id: "new-task", to: `/tasks?${newTask.toString()}`, label: t("tasks.new"), icon: plus }] : []),
        ...(owner ? [{ id: "add-machine", to: "/machines/add", label: t("runners.add"), icon: plus }] : []),
      ],
    },
    {
      name: t("nav.projects"),
      first: FIRST,
      entries: (projects.data ?? []).map((p) => ({
        id: `project:${p.id}`,
        to: `/projects/${encodeURIComponent(p.id)}`,
        label: p.name,
        hint: p.slug,
        icon: <NavIcon page="projects" />,
      })),
    },
    {
      name: t("nav.machines"),
      first: FIRST,
      entries: (machines.data ?? []).map((r) => ({
        id: `machine:${r.id}`,
        to: `/machines/${encodeURIComponent(r.id)}`,
        label: r.hostname,
        icon: <NavIcon page="machines" />,
        status: t(r.status === "approved" ? `runners.availability_${r.availability}` : `runners.status_${r.status}`),
      })),
    },
    {
      name: t("palette.pages"),
      entries: [
        ...navSections(owner).flatMap((s) => s.pages).map((p) => page(navPath[p], t(`nav.${p}`), <NavIcon page={p} />)),
        page("/queues", t("queues.title"), <Icon of={queuesIcon} className="nav-icon" />),
        ...(owner
          ? sections.map((s) =>
              page(s.to, t(`settings.${s.name}`), <Icon of={s.icon} className="nav-icon" />, t(`settings.${s.name}Hint`)))
          : []),
        page("/account/security", t("nav.security"), <NavIcon page="security" />),
        page("/account/notifications", t("nav.notifications"), <NavIcon page="notifications" />),
      ],
    },
  ];
  const { groups: shown, more } = find(groups, query);
  const rows = shown.flatMap((g) => g.entries);
  // Held by its id: a list that arrives late does not move the choice to another row.
  const current = rows.some((r) => r.id === chosen) ? chosen : (rows[0]?.id ?? "");

  const failed = [
    { source: tasks, name: t("nav.tasks") },
    { source: projects, name: t("nav.projects") },
    { source: machines, name: t("nav.machines") },
  ].filter((s) => s.source.isError);

  // Enter follows the link itself, so the router and the unsaved-changes guard see an ordinary click.
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    // Not the Enter that ends a word in an input method (229 in Safari).
    if (e.key !== "Enter" || e.nativeEvent.isComposing || e.keyCode === 229) return;
    e.preventDefault();
    e.currentTarget.querySelector<HTMLElement>('[role="option"][aria-selected="true"]')?.click();
  };

  return (
    <Dialog title={t("nav.search")} onClose={onClose} initialFocus={input} headerEnd={<Button variant="ghost" onClick={onClose}>{t("nav.close")}</Button>}>
      {/* Outside the list: cmdk takes the Enter of everything inside it. */}
      {failed.length > 0 && (
        <div className="palette-failed">
          <p role="alert">{t("palette.failed", { parts: failed.map((f) => f.name).join(", ") })}</p>
          <Button size="sm" onClick={() => failed.forEach((f) => void f.source.refetch())}>{t("app.retry")}</Button>
        </div>
      )}
      <Command className="palette" label={t("palette.label")} shouldFilter={false} vimBindings={false} value={current} onValueChange={setChosen} onKeyDown={onKeyDown}>
        <div className="palette-field">
          <Icon of={searchIcon} />
          <CommandInput
            ref={input}
            value={query}
            onValueChange={(q) => {
              setQuery(q);
              setChosen("");
            }}
            placeholder={t(owner ? "palette.placeholderOwner" : "palette.placeholder")}
            enterKeyHint="go"
          />
        </div>
        <output className="visually-hidden">
          {loading ? t("app.loading") : rows.length ? t("palette.results", { count: rows.length }) : t("palette.emptyTitle")}
        </output>
        <CommandList className="palette-list" label={t("palette.list")} aria-busy={loading || undefined}>
          {!held &&
            shown.map((g) => (
              <CommandGroup key={g.name} heading={g.name}>
                {g.entries.map((r) => (
                  <CommandItem key={r.id} value={r.id} asChild>
                    <Link to={r.to} tabIndex={-1} className="palette-row">
                      {r.icon}
                      <span className="palette-name">
                        {r.label}
                        {r.hint && <span className="palette-hint muted small"> {r.hint}</span>}
                      </span>
                      {r.status && <span className="palette-status muted small">{r.status}</span>}
                    </Link>
                  </CommandItem>
                ))}
              </CommandGroup>
            ))}
        </CommandList>
        {loading && <p className="muted palette-note" aria-hidden="true">{t("app.loading")}</p>}
        {!loading && !rows.length && (
          <div className="palette-note">
            <p>{t("palette.emptyTitle")}</p>
            <p className="muted small">{t(owner ? "palette.emptyTextOwner" : "palette.emptyText")}</p>
          </div>
        )}
        {more && <p className="muted small palette-note">{t("palette.more")}</p>}
      </Command>
    </Dialog>
  );
}
