import { useId, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, useMatch } from "react-router";
import type { QueueItem } from "../../api/types";
import { SelectField } from "../../ui/Field";
import { ErrorState } from "../../ui/feedback";
import { Icon, type IconNode } from "../../ui/Icon";
import { agentIcon, blockedIcon, decisionsIcon, errorIcon, inboxIcon, queuesIcon } from "../../ui/icons";
import { Skeleton } from "../../ui/Skeleton";
import { errorMessage } from "../../ui/errors";
import { taskOf } from "../inbox/WaitingList";
import { useWaiting } from "../inbox/useWaiting";
import type { WaitingItem } from "../inbox/waiting";
import { useProjects } from "../projects/queries";
import { useAgentQueues } from "../queues/api";
import { useKept } from "./useKept";

/** How many rows a group shows before "and N more" leads to its page. */
const SHOWN = 8;

const KIND: Record<"approval" | "blocker" | "alert", { icon: IconNode; word: "workbench.kindDecision" | "workbench.kindBlocked" | "workbench.kindFailure" }> = {
  approval: { icon: decisionsIcon, word: "workbench.kindDecision" },
  blocker: { icon: blockedIcon, word: "workbench.kindBlocked" },
  alert: { icon: errorIcon, word: "workbench.kindFailure" },
};

interface Row {
  key: string;
  title: string;
  href: string;
  project?: string;
  projectId?: string;
  /** What it is (a mixed list: an icon and a word, ux.md) or what happens in it. */
  kind?: (typeof KIND)[keyof typeof KIND];
  note?: string;
}

const isString = (v: unknown): v is string => typeof v === "string";

/**
 * What goes on, as variant B's list (owner's choice 15.12.2026, RFC KIN-A-35 §36): what needs the person, what the agents
 * do now and what comes next. A filter by project. The Start tab (the Overview) shows the same groups wide.
 * Data from the pages that already exist (Waiting for you, Agents' queue): no new server request.
 */
export function WorkList({ userId }: { userId: string }) {
  const { t } = useTranslation();
  const filterId = useId();
  const [project, setProject] = useKept("project", userId, "", isString);
  const projects = useProjects();
  const waiting = useWaiting();
  const queues = useAgentQueues();
  const currentTask = useMatch("/tasks/:id/*")?.params.id;
  const keep = (r: Row) => !project || r.projectId === project;
  const needs = waiting.items.map(needRow).filter(keep);
  const running = taskRows(queues.data?.running ?? [], (q) => q.stepTitle ?? "").filter(keep);
  const next = taskRows(queues.data?.queue ?? [], (q) => (q.position > 0 ? t("workbench.position", { n: q.position }) : t("workbench.held"))).filter(keep);
  const waitFailed = [waiting.approvals, waiting.blockers, waiting.alerts].find((q) => q.isError && !q.data);

  return (
    <div className="stack wb-worklist">
      {(projects.data?.length ?? 0) > 1 && (
        <SelectField id={filterId} label={t("workbench.project")} value={project} onChange={(e) => setProject(e.target.value)} measure="full">
          <option value="">{t("workbench.allProjects")}</option>
          {projects.data!.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </SelectField>
      )}
      <Group icon={inboxIcon} title={t("workbench.needsYou")} more="/inbox" rows={needs} current={currentTask}
        empty={t("workbench.needsYouEmpty")} loading={waiting.approvals.isPending}
        error={waitFailed && <ErrorState message={errorMessage(t, waitFailed.error)} onRetry={() => void waitFailed.refetch()} />} />
      <Group icon={agentIcon} title={t("workbench.working")} more="/queues" rows={running} current={currentTask}
        empty={t("workbench.workingEmpty")} loading={queues.isPending}
        error={queues.isError && !queues.data && <ErrorState message={errorMessage(t, queues.error)} onRetry={() => void queues.refetch()} />} />
      <Group icon={queuesIcon} title={t("workbench.next")} more="/queues" rows={next} current={currentTask}
        empty={t("workbench.nextEmpty")} loading={queues.isPending}
        error={queues.isError && !queues.data && <ErrorState message={errorMessage(t, queues.error)} onRetry={() => void queues.refetch()} />} />
    </div>
  );

  function needRow(item: WaitingItem): Row {
    const task = taskOf(item);
    const first = item.entries[0]!;
    const projectId = first.type === "approval" ? first.approval.projectId : first.type === "blocker" ? first.blocker.projectId : first.alert.projectId;
    const fallback = first.type === "alert" ? { title: t("workbench.kindFailure"), href: "/alerts" } : { title: "", href: "/inbox" };
    return { key: item.key, title: task?.title ?? fallback.title, href: task?.href ?? fallback.href, project: task?.project,
      projectId, kind: KIND[first.type] };
  }
}

/** One row per task, in the queue's order. */
function taskRows(items: QueueItem[], note: (q: QueueItem) => string): Row[] {
  const seen = new Set<string>();
  return items.flatMap((q) => {
    if (seen.has(q.taskId)) return [];
    seen.add(q.taskId);
    return [{ key: q.taskId, title: q.taskTitle, href: `/tasks/${encodeURIComponent(q.taskId)}`, projectId: q.projectId, note: note(q) }];
  });
}

function Group({ icon, title, more, rows, current, empty, loading, error }: {
  icon: IconNode; title: string; more: string; rows: Row[]; current?: string; empty: string; loading: boolean; error: ReactNode;
}) {
  const { t } = useTranslation();
  const id = useId();
  return (
    <section className="wb-group" aria-labelledby={id}>
      <h2 id={id} className="wb-group-title">
        <Icon of={icon} size={16} />
        <span>{title}</span>
        {rows.length > 0 && <span className="muted">{rows.length}</span>}
      </h2>
      {error ? (
        error
      ) : loading ? (
        <Skeleton />
      ) : rows.length === 0 ? (
        <p className="muted">{empty}</p>
      ) : (
        <>
          <ul className="nav-list wb-rows">
            {rows.slice(0, SHOWN).map((r) => (
              <li key={r.key}>
                <Link to={r.href} aria-current={current && r.href === `/tasks/${encodeURIComponent(current)}` ? "page" : undefined}>
                  {r.kind && (
                    <span className="wb-row-kind">
                      <Icon of={r.kind.icon} size={14} />
                      {t(r.kind.word)}
                    </span>
                  )}
                  <span className="wb-row-title">{r.title}</span>
                  {(r.note || r.project) && <span className="wb-row-note muted">{[r.note, r.project].filter(Boolean).join(" · ")}</span>}
                </Link>
              </li>
            ))}
          </ul>
          {rows.length > SHOWN && (
            <Link to={more} className="wb-more">
              {t("workbench.more", { count: rows.length - SHOWN })}
            </Link>
          )}
        </>
      )}
    </section>
  );
}
