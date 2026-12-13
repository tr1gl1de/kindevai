import { useCallback, useState } from "react";
import { useTranslation } from "react-i18next";
import type { Alert, AlertAction, AlertSeverity } from "../../api/types";
import { LevelBadge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { DataTable, type Column, DENSE_LIST_BELOW } from "../../ui/DataTable";
import { FilterBar } from "../../ui/FilterBar";
import { Segmented } from "../../ui/Segmented";
import { EmptyState, ErrorState, FormAlert, PageHeading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { useNotify } from "../../ui/notify";
import { AnalysisDialog, AnalysisStatus } from "./AnalysisDialog";
import { useAlertText } from "./alertText";
import { useAlertAction, useAlerts, type AlertFilter } from "./api";
import { Skeleton } from "../../ui/Skeleton";
import { RelativeTime } from "../../ui/RelativeTime";
import { Intro } from "../../ui/Intro";
import { NameText } from "../../ui/CliText";
import { Menu } from "../../ui/Menu";

const filters: AlertFilter[] = ["active", "all"];

/**
 * Alert Center: anomalies the platform found. The Owner sees platform alerts (runners, storage) and every project;
 * other users see their projects' alerts. Alert First: nothing acts on an alert automatically.
 */
export function AlertsPage() {
  const { t } = useTranslation();
  const [filter, setFilter] = useState<AlertFilter>("active");
  const list = useAlerts(filter);
  return (
    <>
      <PageHeading>{t("alerts.title")}</PageHeading>
      <Intro text={t("alerts.intro")} more={t("alerts.introMore")} />
      <FilterBar
        label={t("alerts.filters")}
        lead={
          <Segmented
            label={t("alerts.filterLabel")}
            value={filter}
            onChange={setFilter}
            options={filters.map((f) => ({ value: f, label: t(`alerts.filter_${f}`) }))}
          />
        }
      />
      {list.isPending ? (
        <Skeleton variant="table" columns={4} />
      ) : list.isError ? (
        <ErrorState message={errorMessage(t, list.error)} onRetry={() => void list.refetch()} />
      ) : list.data.length === 0 ? (
        <EmptyState
          title={t(filter === "active" ? "alerts.emptyActive" : "alerts.emptyAll")}
          mood={filter === "active" ? "success" : "idle"}
        >
          {filter === "active" && <p>{t("alerts.emptyActiveText")}</p>}
        </EmptyState>
      ) : (
        <AlertTable items={list.data} />
      )}
    </>
  );
}

const actions: AlertAction[] = ["acknowledge", "resolve", "dismiss"];
const severityRank: Record<AlertSeverity, number> = { info: 0, warning: 1, critical: 2 };

function AlertTable({ items }: { items: Alert[] }) {
  const { t } = useTranslation();
  const text = useAlertText();
  const act = useAlertAction();
  const notify = useNotify();
  const [error, setError] = useState<string>();
  const [analysis, setAnalysis] = useState<Alert>();
  const closeAnalysis = useCallback(() => setAnalysis(undefined), []);

  async function run(a: Alert, action: AlertAction) {
    setError(undefined);
    try {
      await act.mutateAsync({ id: a.id, action });
      notify(t(`alerts.done_${action}`));
    } catch (err) {
      setError(errorMessage(t, err));
    }
  }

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
          {a.occurrences > 1 && <div className="muted">{t("alerts.occurrences", { count: a.occurrences })}</div>}
        </>
      ),
    },
    // KIN-182: beside the context panel (1440 px) and on a tablet the state and project columns drop out first.
    { key: "project", header: t("alerts.colProject"), render: (a) => a.projectName ?? t("alerts.platform"), hideBelow: 1000 },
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
      render: (a) => <span className="badge">{t(`alerts.state_${a.state}`)}</span>,
      hideBelow: 900,
    },
    {
      key: "actions",
      inList: "actions",
      header: t("alerts.colActions"),
      // KIN-186: one visible action, the next step of the alert's lifecycle; the others in its "…" menu.
      render: (a) => {
        const all: { id: string; label: string; aria: string; run: () => void }[] = [
          ...(a.canManage ? actions.filter((x) => x !== "acknowledge" || a.state === "OPEN") : []).map((x) => ({
            id: x,
            label: t(`alerts.action_${x}`),
            aria: t(`alerts.action_${x}_label`, { alert: text(a) }),
            run: () => void run(a, x),
          })),
          ...((!a.analysisTask || a.analysisTask.failure) && a.canSuggestAnalysis
            ? [{ id: "analysis", label: t("alerts.action_analysis"), aria: t("alerts.action_analysis_label", { alert: text(a) }), run: () => setAnalysis(a) }]
            : []),
        ];
        const [main, ...more] = all;
        if (!main && !a.analysisTask) return <span className="muted">—</span>;
        return (
          <div className="actions">
            {a.analysisTask && <AnalysisStatus task={a.analysisTask} />}
            {main && (
              <div className="alert-actions">
                <Button variant="secondary" size="sm" disabled={act.isPending && main.id !== "analysis"} aria-label={main.aria} onClick={main.run}>
                  {main.label}
                </Button>
                {more.length > 0 && (
                  <Menu
                    label={t("alerts.moreActions_label", { alert: text(a) })}
                    items={more.map((m) => ({ id: m.id, label: m.label, onSelect: m.run, disabled: act.isPending && m.id !== "analysis" }))}
                  />
                )}
              </div>
            )}
          </div>
        );
      },
    },
  ];

  return (
    <>
      <FormAlert message={error} />
      <DataTable
        caption={t("alerts.title")}
        columns={columns}
        rows={items}
        rowKey={(a) => a.id}
        rowId={(a) => `alert-${a.id}`}
        listBelow={DENSE_LIST_BELOW}
      />
      {analysis && <AnalysisDialog alert={analysis} onClose={closeAnalysis} />}
    </>
  );
}
