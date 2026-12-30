import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Blocker, QueueItem } from "../../api/types";
import { BareButton, Button } from "../../ui/Button";
import { Icon } from "../../ui/Icon";
import { closedIcon } from "../../ui/icons";
import { agentLabel } from "../../ui/labels";
import { useAgentQueues } from "../queues/api";
import { isHeld } from "../queues/model";
import { waitLabel } from "../queues/waitLabel";
import type { ChatScope } from "./api";
import { clip, taskPath } from "./text";

/** As the Overview's "working now": its query, so the two ask once. */
const POLL_MS = 15_000;
const SHOWN = 5;

/** Only a page of the panel itself: never `//host` or an address with a scheme. */
export const inPanel = (href: string) => /^\/(?![/\\])/.test(href);

/** One row per task, the first that names it; tasks already counted elsewhere are left out. */
function once<T extends { taskId?: string }>(list: T[], taken: Set<string>): T[] {
  return list.filter((x) => !!x.taskId && !taken.has(x.taskId) && !!taken.add(x.taskId));
}

/**
 * KIN-658: what runs, what waits for the person and what is queued, over the chat's scope, without a question and with no
 * machine: from the queues and the blockers the panel already reads. One row of a fixed height, so a new read moves
 * nothing; it opens into a short list, each line a way to the task or to what has to be decided.
 */
export function WorkStatus({ projectId, projects, waiting, waitingKnown, paused }: {
  projectId: ChatScope;
  /** The chat over all projects: the ones it covers, by id; not known yet while they are read. */
  projects?: ReadonlyMap<string, string>;
  /** What waits for the person in this scope (Waiting.tsx reads it once for both). */
  waiting: Blocker[];
  waitingKnown: boolean;
  paused: boolean;
}) {
  const { t } = useTranslation();
  const q = useAgentQueues(paused ? 0 : POLL_MS, !paused);
  const [open, setOpen] = useState(false);
  const toggle = useRef<HTMLButtonElement>(null);
  const listId = useId();
  const box = useRef<HTMLDivElement>(null);
  // Escape shuts the list, wherever in it the focus is; the drawer around the chat stays.
  useEffect(() => {
    const el = box.current;
    if (!el || !open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.preventDefault();
      setOpen(false);
      toggle.current?.focus();
    };
    el.addEventListener("keydown", onKey);
    return () => el.removeEventListener("keydown", onKey);
  }, [open]);
  const scoped = (i: QueueItem) => (projectId === null ? !!projects?.has(i.projectId) : i.projectId === projectId);
  const known = !!q.data && waitingKnown && (projectId !== null || !!projects);
  const taken = new Set<string>();
  const decide = once(waiting, taken);
  const running = once((q.data?.running ?? []).filter(scoped), taken);
  // Held work too (CI, a limit, a retry): left out, it would read as "nothing is running".
  const queued = once((q.data?.queue ?? []).filter(scoped), taken);
  const counts = { running: running.length, waiting: decide.length, queued: queued.length };
  const idle = counts.running + counts.waiting + counts.queued === 0;
  const where = (id: string, name?: string) => (projectId === null ? (projects?.get(id) ?? name) : undefined);

  let row: ReactNode;
  if (!known) {
    row = q.isError && !q.data ? (
      <p className="work-status-bar muted">
        {t("projectChat.status.unknown")}
        <Button size="sm" variant="ghost" onClick={() => void q.refetch()}>{t("app.retry")}</Button>
      </p>
    ) : <p className="work-status-bar" aria-hidden="true" />;
  } else if (idle) {
    // Nothing to say (calm-ui): the row keeps its room, so a new read moves nothing; a reader hears it from the output.
    row = <p className="work-status-bar" aria-hidden="true" />;
  } else {
    row = (
      <BareButton ref={toggle} className="work-status-bar work-status-toggle" aria-expanded={open} aria-controls={open ? listId : undefined}
        onClick={() => setOpen(!open)}>
        {counts.running > 0 && <span className="work-status-count">{t("projectChat.status.running")} <b>{counts.running}</b></span>}
        {counts.waiting > 0 && <span className="work-status-count" data-attention>{t("projectChat.status.waiting")} <b>{counts.waiting}</b></span>}
        {counts.queued > 0 && <span className="work-status-count">{t("projectChat.status.queued")} <b>{counts.queued}</b></span>}
        <Icon of={closedIcon} size={16} className="work-status-chevron" />
      </BareButton>
    );
  }
  return (
    <div className="work-status" ref={box}>
      {/* Says the counts when they change, and only then. */}
      <output className="visually-hidden">{known ? (idle ? t("projectChat.status.idle") : t("projectChat.status.summary", counts)) : ""}</output>
      {row}
      {open && known && !idle && (
        <div id={listId} className="work-status-list">
          <Group title={t("projectChat.status.waiting")} more="/blockers?mine=1" rows={decide.map((b) => ({
            key: b.id, to: inPanel(b.where.href) ? b.where.href : taskPath(b.taskId!), title: b.title, project: where(b.projectId, b.projectName),
            what: [t(`blockers.kind_${b.kind}`), b.stepTitle],
          }))} />
          <Group title={t("projectChat.status.running")} more="/queues" rows={running.map((i) => ({
            key: i.id, to: taskPath(i.taskId), title: i.taskTitle, project: where(i.projectId),
            what: [i.phase && t(`queues.phase_${i.phase}`), i.stepTitle, i.agent && agentLabel(t, i.agent)],
          }))} />
          <Group title={t("projectChat.status.queued")} more="/queues" rows={queued.map((i) => ({
            key: i.id, to: taskPath(i.taskId), title: i.taskTitle, project: where(i.projectId), what: [isHeld(i) && i.waitReason ? waitLabel(t, i.waitReason) : undefined, i.stepTitle],
          }))} />
        </div>
      )}
    </div>
  );
}

interface Row {
  key: string;
  to: string;
  title: string;
  project?: string;
  what: (string | undefined)[];
}

function Group({ title, rows, more }: { title: string; rows: Row[]; more: string }) {
  const { t } = useTranslation();
  const heading = useId();
  if (rows.length === 0) return null;
  return (
    <section aria-labelledby={heading}>
      <h3 id={heading} className="work-status-title">{title}</h3>
      <ul className="plain-list">
        {rows.slice(0, SHOWN).map((r) => (
          <li key={r.key} className="work-status-row">
            <Link className="tap-link chat-task-link" to={r.to}>{clip(r.title, 120)}</Link>
            {[r.project && clip(r.project, 60), ...r.what.map((w) => w && clip(w, 120))].filter(Boolean).map((w, i) => (
              <span key={i} className="work-status-what">{w}</span>
            ))}
          </li>
        ))}
      </ul>
      {rows.length > SHOWN && <p className="work-status-more"><Link className="tap-link" to={more}>{t("projectChat.status.all", { count: rows.length })}</Link></p>}
    </section>
  );
}
