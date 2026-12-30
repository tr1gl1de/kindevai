import { useId } from "react";
import { useTranslation } from "react-i18next";
import type { Alert, AlertSeverity } from "../../api/types";
import { Badge, LevelBadge } from "../../ui/Badge";
import { DataTable, type Column } from "../../ui/DataTable";
import { FilterBar } from "../../ui/FilterBar";
import { Segmented } from "../../ui/Segmented";
import { EmptyState, ErrorState, FormAlert } from "../../ui/feedback";
import { errorMessage, useLoadFailed } from "../../ui/errors";
import { useLastShown } from "../../ui/lastShown";
import { NotApplied } from "../../ui/NotApplied";
import { Skeleton } from "../../ui/Skeleton";
import { RelativeTime } from "../../ui/RelativeTime";
import { Intro } from "../../ui/Intro";
import { NameText } from "../../ui/CliText";
import { useUrlParams } from "../../ui/useUrlParams";
import { AlertActions, useAlertActions } from "./AlertActions";
import { useAlerts, type AlertFilter } from "./api";
import { useAlertText } from "./alertText";

const filters: AlertFilter[] = ["active", "all"];

/**
 * "Failures" of Waiting for you (the Alert Center): anomalies the platform found. The Owner sees platform alerts
 * (runners, storage) and every project; other users see their projects' alerts. Alert First: nothing acts on an alert
 * automatically. `?state=all` keeps the closed ones in view.
 */
export function AlertsPage() {
  const { t } = useTranslation();
  const [params, change] = useUrlParams();
  const filter: AlertFilter = params.get("state") === "all" ? "all" : "active";
  const list = useLastShown(useAlerts(filter), "", filter, true);
  const failed = useLoadFailed(list);
  const sign = useId();
  return (
    <>
      <Intro text={t("alerts.intro")} more={t("alerts.introMore")} />
      <FilterBar
        label={t("alerts.filters")}
        lead={
          <Segmented
            label={t("alerts.filterLabel")}
            value={filter}
            onChange={(f) => change((p) => (f === "all" ? p.set("state", f) : p.delete("state")))}
            options={filters.map((f) => ({ value: f, label: t(`alerts.filter_${f}`) }))}
          />
        }
      />
      <NotApplied q={list} id={sign} />
      {list.isPending ? (
        <Skeleton variant="table" columns={4} />
      ) : failed || !list.data ? (
        <ErrorState message={errorMessage(t, list.error)} onRetry={() => void list.refetch()} />
      ) : list.data.length === 0 ? (
        !list.notApplied && <EmptyState
          title={t(filter === "active" ? "alerts.emptyActive" : "alerts.emptyAll")}
          mood={filter === "active" ? "success" : "idle"}
        >
          {filter === "active" && <p>{t("alerts.emptyActiveText")}</p>}
        </EmptyState>
      ) : (
        <AlertTable items={list.data} off={list.notApplied ? sign : undefined} />
      )}
    </>
  );
}

const severityRank: Record<AlertSeverity, number> = { info: 0, warning: 1, critical: 2 };

/** `off`: the rows are kept under a failed filter and may be out of date: the id of what says so. */
function AlertTable({ items, off }: { items: Alert[]; off?: string }) {
  const { t } = useTranslation();
  const text = useAlertText();
  const actions = useAlertActions();

  const columns: Column<Alert>[] = [
    {
      key: "severity",
      inList: "status",
      header: t("alerts.colSeverity"),
      render: (a) => <LevelBadge level={a.severity}>{t(`alerts.severity_${a.severity}`)}</LevelBadge>,
      sortValue: (a) => severityRank[a.severity],
    },
    {
      key: "alert",
      inList: "title",
      header: t("alerts.colAlert"),
      render: (a) => (
        <>
          <span>
            <NameText>{text(a)}</NameText>
          </span>
        </>
      ),
    },
    {
      key: "seen",
      inList: "facts",
      header: t("alerts.colSeen"),
      render: (a) => <RelativeTime iso={a.lastSeenAt} />,
      sortValue: (a) => a.lastSeenAt,
    },
    {
      key: "state",
      inList: "facts",
      header: t("alerts.colState"),
      render: (a) => <Badge>{t(`alerts.state_${a.state}`)}</Badge>,
    },
    // KIN-680: last of the line's facts, so a long name never pushes the time and the state out of it.
    { key: "project", inList: "facts", header: t("alerts.colProject"), render: (a) => a.projectName ?? t("alerts.platform") },
    // Not in the line (three facts): it opens with the row's details.
    { key: "occurrences", header: t("alerts.colOccurrences"), render: (a) => t("alerts.occurrences", { count: a.occurrences }) },
    {
      key: "actions",
      inList: "actions",
      header: t("alerts.colActions"),
      render: (a) => <AlertActions alert={a} text={text(a)} {...actions} off={off} none={<span className="muted">—</span>} />,
    },
  ];

  return (
    <>
      <FormAlert message={actions.error?.message} />
      <DataTable
        caption={t("alerts.title")}
        columns={columns}
        rows={items}
        rowKey={(a) => a.id}
        rowId={(a) => `alert-${a.id}`}
        // KIN-680: a list wherever its width is known: a failure is a title, one meta line and its action.
        listBelow={Number.MAX_SAFE_INTEGER}
      />
      {actions.dialog}
    </>
  );
}
