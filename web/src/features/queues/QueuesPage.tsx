import { useId, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router";
import type { AgentQueues, QueueItem, QueueRunnerAvailability } from "../../api/types";
import { Badge, type Tone } from "../../ui/Badge";
import { Button, buttonClass } from "../../ui/Button";
import { Section } from "../../ui/Card";
import { Name } from "../../ui/CliText";
import { errorMessage } from "../../ui/errors";
import { EmptyState, ErrorState } from "../../ui/feedback";
import { Icon } from "../../ui/Icon";
import { tasksIcon } from "../../ui/icons";
import { agentLabel } from "../../ui/labels";
import { PageHeader } from "../../ui/PageHeader";
import { Intro } from "../../ui/Intro";
import { Segmented } from "../../ui/Segmented";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { Skeleton } from "../../ui/Skeleton";
import { useProjects } from "../projects/api";
import { useAgentQueues } from "./api";
import { readView, splitQueue, unplaced, VIEWS, type QueueView } from "./model";
import { GroupWork, QueueItems, useQueueActionsCode, type QueueNames } from "./QueueItems";
import { runnerName } from "./runnerName";
import { RunnerSlots } from "./RunnerSlots";
import "./queues.css";

/**
 * What the agents do now and what starts next (KIN-247, KB KIN-A-33 F5): in the scheduler's start order, per runner or
 * per AI CLI; work held for an approval, CI or a limit is kept apart, because it has no place in the order yet.
 */
export function QueuesPage() {
  const { t } = useTranslation();
  const q = useAgentQueues();
  const loading = useFirstLoad(q, useProjects(), useQueueActionsCode()); // the projects' names and the actions are in every row
  return (
    <div className="queues-page">
      <PageHeader back={{ to: "/inbox", label: t("nav.inbox") }} title={t("queues.title")} />
      <Intro text={t("queues.intro")} more={t("queues.etaNote")} />
      {q.isPending || loading ? (
        <Skeleton variant="card" lines={4} />
      ) : !q.data ? (
        <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : (
        <>
          {q.isError && (
            <div className="warning">
              <p role="alert">{t("queues.stale", { error: errorMessage(t, q.error) })}</p>
              <Button size="sm" onClick={() => void q.refetch()}>{t("app.retry")}</Button>
            </div>
          )}
          <Queues q={q.data} />
        </>
      )}
    </div>
  );
}

function Queues({ q }: { q: AgentQueues }) {
  const { t } = useTranslation();
  const [params, setParams] = useSearchParams();
  const view = readView(params);
  const projects = useProjects();
  const names: QueueNames = {
    project: (id) => projects.data?.find((p) => p.id === id)?.name,
    runner: (id) => runnerName(t, id, q.runners.find((r) => r.id === id)?.name),
  };
  const { waiting, held } = splitQueue(q);
  const idle = q.running.length === 0 && q.queue.length === 0;

  const choose = (v: QueueView) => setParams(v === "order" ? {} : { view: v }, { replace: true });
  return (
    <>
      <Segmented label={t("queues.viewLabel")} value={view} onChange={choose} options={VIEWS.map((v) => ({ value: v, label: t(`queues.view_${v}`) }))} />
      {q.paused && <p className="warning">{t("queues.paused")}</p>}
      {view === "order" && (idle ? <Idle /> : <StartOrder q={q} waiting={waiting} names={names} />)}
      {view === "runners" && <ByRunner q={q} waiting={waiting} names={names} />}
      {view === "agents" && <ByAgent q={q} waiting={waiting} names={names} />}
      {held.length > 0 && (
        <Part title={t("queues.held")} count={held.length} hint={t("queues.heldHint")}>
          <QueueItems items={held} names={names} />
        </Part>
      )}
      {q.truncated && <p className="muted">{t("queues.truncated", { count: q.running.length + q.queue.length })}</p>}
    </>
  );
}

function Idle() {
  const { t } = useTranslation();
  return (
    <EmptyState title={t("queues.emptyTitle")} action={<Link className={buttonClass()} to="/tasks"><Icon of={tasksIcon} />{t("queues.openTasks")}</Link>}>
      <p>{t("queues.emptyText")}</p>
    </EmptyState>
  );
}

function Part({ title, count, hint, children }: { title: string; count: number; hint?: string; children: ReactNode }) {
  const id = useId();
  return (
    <section className="queue-part" aria-labelledby={id}>
      <h2 id={id}>
        {title} <span className="muted queue-count">{count}</span>
      </h2>
      {hint && <p className="muted small">{hint}</p>}
      {children}
    </section>
  );
}

function StartOrder({ q, waiting, names }: { q: AgentQueues; waiting: QueueItem[]; names: QueueNames }) {
  const { t } = useTranslation();
  return (
    <>
      <Part title={t("queues.running")} count={q.running.length}>
        {q.running.length > 0 ? <QueueItems items={q.running} names={names} side /> : <p className="muted">{t("queues.runningEmpty")}</p>}
      </Part>
      <Part title={t("queues.waiting")} count={waiting.length} hint={waiting.length > 1 ? t("queues.waitingHint") : undefined}>
        {waiting.length > 0 ? <QueueItems items={waiting} names={names} /> : <p className="muted">{t("queues.waitingEmpty")}</p>}
      </Part>
    </>
  );
}

const AVAILABILITY_TONE: Record<QueueRunnerAvailability, Tone> = {
  online: "success", offline: "danger", disabled: "neutral", pending: "warning", revoked: "neutral",
};

function ByRunner({ q, waiting, names }: { q: AgentQueues; waiting: QueueItem[]; names: QueueNames }) {
  const { t } = useTranslation();
  const rest = unplaced(waiting, q.runners);
  return (
    <>
      {q.runners.length === 0 && (
        <EmptyState title={t("queues.noRunnersTitle")}>
          <p>{t("queues.noRunnersText")}</p>
        </EmptyState>
      )}
      <div className="queue-groups">
        {q.runners.map((r) => (
          <Section
            key={r.id}
            title={<Name>{names.runner(r.id)}</Name>}
            actions={<Badge tone={AVAILABILITY_TONE[r.availability]}>{t(`queues.availability_${r.availability}`)}</Badge>}
          >
            <RunnerSlots r={r} name={names.runner(r.id)} />
            <GroupWork running={r.running} queued={r.queued} names={names} showRunner={false} />
          </Section>
        ))}
      </div>
      {rest.length > 0 && (
        <Part title={t("queues.unplaced")} count={rest.length} hint={t("queues.unplacedHint")}>
          <QueueItems items={rest} names={names} />
        </Part>
      )}
    </>
  );
}

function ByAgent({ q, waiting, names }: { q: AgentQueues; waiting: QueueItem[]; names: QueueNames }) {
  const { t } = useTranslation();
  const rest = unplaced(waiting, q.agents);
  return (
    <>
      {q.agents.length === 0 && rest.length === 0 && (
        <EmptyState title={t("queues.noAgentsTitle")}>
          <p>{t("queues.noAgentsText")}</p>
        </EmptyState>
      )}
      <div className="queue-groups">
        {q.agents.map((a) => (
          <Section key={a.agent} title={agentLabel(t, a.agent)}>
            <GroupWork running={a.running} queued={a.queued} names={names} showRunner />
          </Section>
        ))}
      </div>
      {rest.length > 0 && (
        <Part title={t("queues.unplacedAgents")} count={rest.length} hint={t("queues.unplacedAgentsHint")}>
          <QueueItems items={rest} names={names} />
        </Part>
      )}
    </>
  );
}
