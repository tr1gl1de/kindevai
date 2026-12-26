import { useId, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, useMatch } from "react-router";
import type { QueueItem } from "../../api/types";
import { SelectField } from "../../ui/Field";
import { ErrorState } from "../../ui/feedback";
import { Icon, type IconNode } from "../../ui/Icon";
import { blockedIcon, decisionsIcon, errorIcon } from "../../ui/icons";
import { Skeleton } from "../../ui/Skeleton";
import { useCappedWait } from "../../ui/useCappedWait";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { errorMessage } from "../../ui/errors";
import { taskOf } from "../inbox/WaitingList";
import { useWaiting } from "../inbox/useWaiting";
import type { WaitingItem } from "../inbox/waiting";
import { useProjects } from "../projects/queries";
import { useAgentQueues } from "../queues/api";
import { useAlertText } from "../alerts/alertText";
import { useKept } from "./useKept";

/** How many rows a group shows before "and N more" leads to its page. */
const SHOWN = 8;
/** The panel is on every page: the Overview's pace, not the queue page's 5 s (TanStack takes the shortest of all). */
const PANEL_POLL_MS = 15_000;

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
  /** What it is (a mixed list: a sign and its hidden word) or what happens in it. */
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
  const queues = useAgentQueues(PANEL_POLL_MS);
  const alertText = useAlertText();
  const currentTask = useMatch("/tasks/:id/*")?.params.id;
  // A remembered project the person no longer sees filters nothing; a failure of the platform belongs to every project.
  const active = projects.data?.some((p) => p.id === project) ? project : "";
  const keep = (r: Row) => !active || !r.projectId || r.projectId === active;
  // KIN-481: a step whose agent waits for the person's answer needs them, not the queue: it stands under "Needs you".
  // Only for who may answer it (KIN-591, the server's canWork): for others it is one more task that waits.
  const asks = (q: QueueItem) => q.waitReason === "decision" && q.canWork;
  const waitingRows = waiting.items.map(needRow);
  const nameOf = (id: string) => projects.data?.find((p) => p.id === id)?.name;
  const asked = taskRows((queues.data?.queue ?? []).filter(asks), nameOf, () => t("decisions.waitsForYou"))
    .filter((r) => !waitingRows.some((w) => w.href === r.href))
    .map((r) => ({ ...r, key: `decision-${r.key}`, kind: KIND.approval }));
  const needs = [...waitingRows, ...asked].filter(keep);
  const running = taskRows(queues.data?.running ?? [], nameOf, (q) => q.stepTitle ?? "").filter(keep);
  const next = taskRows((queues.data?.queue ?? []).filter((q) => !asks(q)), nameOf, (q) => (q.position > 0 ? t("workbench.position", { n: q.position }) : t("workbench.held"))).filter(keep);
  const parts = [waiting.approvals, waiting.blockers, waiting.alerts];
  // KIN-604: a group is as tall as its rows, so one that fills after the others moves them: all show together. Not for
  // long: a source that hangs must not hide "Needs you"; each group then shows as it comes.
  const loading = useCappedWait(useFirstLoad(projects, ...parts, queues));
  const waitFailed = parts.find((q) => q.isError && !q.data);

  return loading ? (
    <div className="stack wb-worklist">
      <Skeleton variant="card" lines={8} />
    </div>
  ) : (
    <div className="stack wb-worklist">
      {(projects.data?.length ?? 0) > 1 && (
        <SelectField id={filterId} label={t("workbench.project")} value={active} onChange={(e) => setProject(e.target.value)} measure="full">
          <option value="">{t("workbench.allProjects")}</option>
          {projects.data!.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </SelectField>
      )}
      <Group title={t("workbench.needsYou")} more="/inbox" rows={needs} current={currentTask}
        empty={t("workbench.needsYouEmpty")} loading={parts.some((q) => q.isPending)}
        error={waitFailed && <ErrorState message={errorMessage(t, waitFailed.error)} onRetry={() => void waitFailed.refetch()} />} />
      <Group title={t("workbench.working")} more="/queues" rows={running} current={currentTask}
        empty={t("workbench.workingEmpty")} loading={queues.isPending}
        error={queues.isError && !queues.data && <ErrorState message={errorMessage(t, queues.error)} onRetry={() => void queues.refetch()} />} />
      <Group title={t("workbench.next")} more="/queues" rows={next} current={currentTask}
        empty={t("workbench.nextEmpty")} loading={queues.isPending}
        error={queues.isError && !queues.data && <ErrorState message={errorMessage(t, queues.error)} onRetry={() => void queues.refetch()} />} />
      <Link to="/queues" className="wb-more">{t("userMenu.queue")}</Link>
    </div>
  );

  function needRow(item: WaitingItem): Row {
    const task = taskOf(item);
    const first = item.entries[0]!;
    // KIN-568: a task with the agent's question needs an answer: say so, whatever else holds it.
    const asking = item.entries.some((e) => e.type === "blocker" && e.blocker.kind === "decision");
    const projectId = item.entries
      .map((e) => (e.type === "approval" ? e.approval.projectId : e.type === "blocker" ? e.blocker.projectId : e.alert.projectId))
      .find(Boolean);
    // Without a task: a blocker by its own title, a failure by what it says.
    const title = task?.title || (first.type === "alert" ? alertText(first.alert) : first.type === "blocker" ? first.blocker.title : "");
    return { key: item.key, title, href: task?.href ?? (first.type === "alert" ? "/alerts" : "/inbox"), project: task?.project,
      projectId, kind: asking ? KIND.approval : KIND[first.type], note: asking ? t("decisions.waitsForYou") : undefined };
  }
}

/** One row per task, in the queue's order. */
function taskRows(items: QueueItem[], nameOf: (projectId: string) => string | undefined, note: (q: QueueItem) => string): Row[] {
  const seen = new Set<string>();
  return items.flatMap((q) => {
    if (seen.has(q.taskId)) return [];
    seen.add(q.taskId);
    return [{ key: q.taskId, title: q.taskTitle, href: `/tasks/${encodeURIComponent(q.taskId)}`, projectId: q.projectId, project: nameOf(q.projectId), note: note(q) }];
  });
}

function Group({ title, more, rows, current, empty, loading, error }: {
  title: string; more: string; rows: Row[]; current?: string; empty: string; loading: boolean; error: ReactNode;
}) {
  const { t } = useTranslation();
  const id = useId();
  return (
    <section className="wb-group" aria-labelledby={id}>
      <h2 id={id} className="wb-group-title">
        {title}
      </h2>
      {error && rows.length === 0 ? (
        error
      ) : loading && rows.length === 0 ? (
        <Skeleton />
      ) : rows.length === 0 ? (
        <p className="muted">{empty}</p>
      ) : (
        <>
          <ul className="nav-list wb-rows">
            {rows.slice(0, SHOWN).map((r) => {
              // The project first: what is cut at the panel's edge is the end of the note.
              const meta = [r.project, r.note].filter(Boolean).join(" · ");
              const named = r.kind ? `${t(r.kind.word)}: ${r.title}` : r.title;
              return (
                <li key={r.key}>
                  <Link to={r.href} title={[named, meta].filter(Boolean).join("\n")} aria-current={current && r.href === `/tasks/${encodeURIComponent(current)}` ? "location" : undefined}>
                    <span className="wb-row-title">
                      {r.kind && <span className="visually-hidden">{t(r.kind.word)}: </span>}
                      {r.title}
                    </span>
                    {/* At the row's end: every title of the panel starts on one line. */}
                    {r.kind && <Icon of={r.kind.icon} size={16} className="wb-row-kind" />}
                    {meta && <span className="wb-row-note muted">{meta}</span>}
                  </Link>
                </li>
              );
            })}
          </ul>
          {rows.length > SHOWN && (
            <Link to={more} className="wb-more">
              {t("workbench.more", { count: rows.length - SHOWN })}
            </Link>
          )}
          {error}
        </>
      )}
    </section>
  );
}
