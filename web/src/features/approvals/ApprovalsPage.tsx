import { useId } from "react";
import { useTranslation } from "react-i18next";
import type { Approval } from "../../api/types";
import { DataTable, type Column, DENSE_LIST_BELOW } from "../../ui/DataTable";
import { FilterBar } from "../../ui/FilterBar";
import { Segmented } from "../../ui/Segmented";
import { EmptyState, ErrorState } from "../../ui/feedback";
import { errorMessage, useLoadFailed, useShownData } from "../../ui/errors";
import { useLastShown } from "../../ui/lastShown";
import { NotApplied } from "../../ui/NotApplied";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { useUrlParams } from "../../ui/useUrlParams";
import { Incomplete } from "../inbox/Incomplete";
import { useWaiting } from "../inbox/useWaiting";
import { groupApprovals } from "../inbox/waiting";
import { WaitingList } from "../inbox/WaitingList";
import { useApprovals, type ApprovalFilter } from "./api";
import { RiskBadge, StateBadge } from "./badges";
import { Skeleton } from "../../ui/Skeleton";
import { RelativeTime } from "../../ui/RelativeTime";
import { Intro } from "../../ui/Intro";

const filters: ApprovalFilter[] = ["pending", "decided", "all"];

/**
 * "Decisions" of Waiting for you (the Approval Center): the Owner sees every project; a Project Admin sees the projects
 * they administer. What waits is grouped by task; `?state=decided|all` is the history.
 */
export function ApprovalsPage() {
  const { t } = useTranslation();
  const [params, change] = useUrlParams();
  const filter = filters.find((f) => f === params.get("state")) ?? "pending";
  return (
    <>
      <Intro text={t("approvals.intro")} more={t("approvals.introMore")} />
      <FilterBar
        label={t("approvals.filters")}
        lead={
          <Segmented
            label={t("approvals.filterLabel")}
            value={filter}
            onChange={(f) => change((p) => (f === "pending" ? p.delete("state") : p.set("state", f)))}
            options={filters.map((f) => ({ value: f, label: t(`approvals.filter_${f}`) }))}
          />
        }
      />
      {filter === "pending" ? <Pending /> : <History filter={filter} />}
    </>
  );
}

/** The requests of one task together, each with the link to its own page: nothing is decided from the list. */
function Pending() {
  const { t } = useTranslation();
  const { approvals, blockers, owner } = useWaiting();
  const loading = useFirstLoad(approvals, blockers);
  const later = useId();
  const data = useShownData(approvals);
  const holds = useShownData(blockers);
  if (approvals.isPending || loading) return <Skeleton variant="card" lines={3} />;
  if (!data) return <ErrorState message={errorMessage(t, approvals.error)} onRetry={() => void approvals.refetch()} />;
  if (data.length === 0) {
    return owner ? (
      <EmptyState title={t("approvals.emptyPending")} mood="success">
        <p>{t("approvals.emptyPendingText")}</p>
      </EmptyState>
    ) : (
      <EmptyState title={t("approvals.emptyPending")}>
        <p>{t("approvals.emptyNotOwner")}</p>
      </EmptyState>
    );
  }
  const groups = groupApprovals(data, holds?.blockers, owner);
  return (
    <>
      {/* Without the blockers it is unknown which merges can be decided already. */}
      {owner && <Incomplete parts={[{ name: "blockers", query: blockers }]} />}
      {!owner && <p className="muted">{t("approvals.ownerOnly")}</p>}
      {groups.ready.length > 0 ? <WaitingList items={groups.ready} owner={owner} /> : <p className="muted">{t("approvals.emptyPending")}</p>}
      {groups.later.length > 0 && (
        <section aria-labelledby={later} className="page-section">
          <h2 id={later}>{t("approvals.later")}</h2>
          <p className="muted">{t("approvals.integrateWait")}</p>
          <WaitingList items={groups.later} owner={owner} level={3} explained />
        </section>
      )}
    </>
  );
}

function History({ filter }: { filter: ApprovalFilter }) {
  const { t } = useTranslation();
  const list = useLastShown(useApprovals(filter), "history", filter, true);
  const failed = useLoadFailed(list);
  if (list.isPending) return <Skeleton variant="table" columns={4} />;
  if (failed || !list.data) return <ErrorState message={errorMessage(t, list.error)} onRetry={() => void list.refetch()} />;
  return (
    <>
      <NotApplied q={list} />
      {list.data.length > 0 ? <ApprovalTable items={list.data} /> : !list.notApplied && <EmptyState title={t("approvals.emptyOther")} />}
    </>
  );
}

function ApprovalTable({ items }: { items: Approval[] }) {
  const { t } = useTranslation();
  const columns: Column<Approval>[] = [
    { key: "task", header: t("approvals.colTask"), render: (a) => a.taskTitle, sortValue: (a) => a.taskTitle, className: "cell-main" },
    // KIN-182: beside the context panel (1440 px) and on a tablet the project and plan columns drop out first.
    {
      key: "project",
      header: t("approvals.colProject"),
      render: (a) => a.projectName,
      sortValue: (a) => a.projectName ?? "",
      hideBelow: 900,
      className: "cell-clip",
    },
    {
      key: "request",
      inList: "facts",
      header: t("approvals.colRequest"),
      render: (a) => (
        <>
          {t(`approvals.scope_${a.scope}`)}
          {a.reason === "scope_exceeded" && <div className="muted">{t("approvals.reason_scope_exceeded")}</div>}
          {a.reason === "conflict_resolved" && <div className="muted">{t("approvals.reason_conflict_resolved")}</div>}
        </>
      ),
    },
    { key: "risk", inList: "status", header: t("approvals.colRisk"), render: (a) => <RiskBadge risk={a.risk} />, sortValue: (a) => a.risk },
    { key: "revision", header: t("approvals.colRevision"), render: (a) => a.planRevision, hideBelow: 1000 },
    {
      key: "requested",
      inList: "facts",
      header: t("approvals.colRequested"),
      render: (a) => <RelativeTime iso={a.requestedAt} />,
      sortValue: (a) => a.requestedAt,
      className: "cell-nowrap",
    },
    { key: "state", inList: "status", header: t("approvals.colState"), render: (a) => <StateBadge state={a.state} /> },
  ];
  return (
    <DataTable
      caption={t("approvals.title")}
      columns={columns}
      rows={items}
      rowKey={(a) => a.id}
      rowHref={(a) => `/approvals/${encodeURIComponent(a.id)}`}
      listBelow={DENSE_LIST_BELOW}
    />
  );
}
