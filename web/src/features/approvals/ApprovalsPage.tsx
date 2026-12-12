import { useTranslation } from "react-i18next";
import { useState } from "react";
import type { Approval } from "../../api/types";
import { DataTable, type Column, DENSE_LIST_BELOW } from "../../ui/DataTable";
import { FilterBar } from "../../ui/FilterBar";
import { Segmented } from "../../ui/Segmented";
import { EmptyState, ErrorState, PageHeading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { useApprovals, type ApprovalFilter } from "./api";
import { RiskBadge, StateBadge } from "./badges";
import { Skeleton } from "../../ui/Skeleton";
import { RelativeTime } from "../../ui/RelativeTime";
import { Intro } from "../../ui/Intro";

const filters: ApprovalFilter[] = ["pending", "decided", "all"];

/** Approval Center list: the Owner sees every project; a Project Admin sees the projects they administer. */
export function ApprovalsPage() {
  const { t } = useTranslation();
  const [filter, setFilter] = useState<ApprovalFilter>("pending");
  const list = useApprovals(filter);

  return (
    <>
      <PageHeading>{t("approvals.title")}</PageHeading>
      <Intro text={t("approvals.intro")} more={t("approvals.introMore")} />
      <FilterBar
        label={t("approvals.filters")}
        lead={
          <Segmented
            label={t("approvals.filterLabel")}
            value={filter}
            onChange={setFilter}
            options={filters.map((f) => ({ value: f, label: t(`approvals.filter_${f}`) }))}
          />
        }
      />
      {list.isPending ? (
        <Skeleton variant="table" columns={4} />
      ) : list.isError ? (
        <ErrorState message={errorMessage(t, list.error)} onRetry={() => void list.refetch()} />
      ) : list.data.length === 0 ? (
        <EmptyState
          title={t(filter === "pending" ? "approvals.emptyPending" : "approvals.emptyOther")}
          mood={filter === "pending" ? "success" : "idle"}
        >
          {filter === "pending" && <p>{t("approvals.emptyPendingText")}</p>}
        </EmptyState>
      ) : (
        <ApprovalTable items={list.data} />
      )}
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
